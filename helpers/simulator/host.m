// Hammock Simulator: the process that shows and drives simulator panes.
//
// One host per daemon, like the browser host. It talks to CoreSimulator and
// SimulatorKit (private frameworks; see docs/internals/simulator-panes.md) so
// that no Simulator.app window is needed:
//
// - Display: a device's framebuffer is an IOSurface, updated in place. The
//   host puts it in a layer of its own CAContext; the app shows that context
//   through CALayerHost (as browser panes do), so frames are never copied.
// - Input: touches, buttons and keys become Indigo HID messages sent through
//   SimulatorKit's HID client.
// - Screenshots for agents, as PNG.
// - Video for remote viewers (the iPhone, guests): H.264 per viewer
//   (helpers/media/encoder.m), sent on a "media" connection (ADR-0012).
//
// The host outlives the app and the daemon; devices keep running. It quits
// after a while with no clients.
//
// Protocol: newline-delimited JSON over a Unix socket, any number of clients.
// "id" is the pane id; "udid" the device.
//   client -> host: open {id, udid}, close {id}, attach {id}, detach {id},
//                   touch {id, phase: down|move|up, x, y (0..1 of the screen)},
//                   button {id, name: home|lock|siri|side|keyboard},
//                   remote {id, name: up|down|left|right|select|menu|home|
//                   play_pause|volume_up|volume_down|mute|siri, phase: down|up}
//                   (an Apple TV's Siri Remote: its own consumer-page usages),
//                   rotate {id, value, seq}, gesture {id, paths, seq} (through the
//                   device's XCTest runner; a foldable rotates through its guest
//                   helper), hinge {id, angle, ms, seq} (a foldable's fold),
//                   describe {id, x, y (0..1 of the screen as it shows), seq}
//                   (the accessibility element there, through the runner:
//                   runnerResult has element, or null),
//                   text {id, text}, key {id, usage, shift, cmd},
//                   paste {id, text} (through the device's pasteboard),
//                   copy {id, seq} (⌘C, then the device's pasteboard),
//                   shot {id, seq}, devices {seq}, barrier {seq} (answered
//                   once the lines before it are handled), quit,
//                   media (this connection carries video from now on)
//   on a media connection:
//                   encode {id, sid, bitrate, fps, maxPixels} (a viewer's
//                   session), rate {sid, bitrate, fps}, keyframe {sid},
//                   refresh {sid} (after a loss: a frame from an acknowledged
//                   long-term reference), ltr {sid, tokens} (LTR frames the
//                   viewer has), hold {sid, on} (pause encoding while the
//                   viewer's link is backed up), stop {sid}
//   host -> client: hello {pid, built, ids}, state {id, udid, name, booted,
//                   w, h (points), scale, chrome (a .devicechrome's Resources
//                   directory), mask (the screen's shape, a PDF)},
//                   layer {id, ctx} (to viewers), copyResult {seq, text},
//                   shotResult {seq, png | error}, devicesResult {seq, devices},
//                   barrierResult {seq}, runnerResult {seq, error?}; state
//                   also has foldable, hinge, platform (iOS or tvOS); each
//                   device listed has platform too
//   on a media connection, after one line {"t":"mediaReady"}: binary
//   records as HammockMediaRecord writes them (helpers/media/encoder.h): sid,
//   flags (keyframe, refresh), capture time, size, LTR token, then the frame
//   (AVCC; keyframes lead with their parameter sets: VPS, SPS and PPS for
//   HEVC, SPS and PPS for H.264).
#import <AppKit/AppKit.h>
#import <AVFoundation/AVFoundation.h>
#import <CoreMediaIO/CMIOHardware.h>
#import <ImageIO/ImageIO.h>
#import <CoreImage/CoreImage.h>
#import <Accelerate/Accelerate.h>
#import <CoreVideo/CoreVideo.h>
#import <IOSurface/IOSurface.h>
#import <VideoToolbox/VideoToolbox.h>

#import "../media/encoder.h"
#import <QuartzCore/QuartzCore.h>
#import <Security/Security.h>
#import <objc/message.h>
#import <objc/runtime.h>
#include <dlfcn.h>
#include <xpc/xpc.h>
#include <sys/mman.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/un.h>
#include <unistd.h>

#include "../common/peer.h"

@interface CAContext : NSObject
+ (instancetype)contextWithCGSConnection:(uint32_t)cid options:(NSDictionary *)opts;
@property(readonly) uint32_t contextId;
@property(retain) CALayer *layer;
@end
extern uint32_t CGSMainConnectionID(void);
@interface CALayer (Private)
- (void)setContentsChanged;  // re-read an IOSurface updated in place
@end

// SimulatorKit's Indigo HID message builders (Xcode 27 signatures).
typedef void *(*MouseFn)(CGPoint *, CGPoint *, uint32_t target, NSEventType type, uint32_t edge, double w, double h);
typedef void *(*ButtonFn)(uint32_t source, uint32_t direction, uint32_t target);
typedef void *(*KeyFn)(uint32_t usage, uint32_t direction);
// Any HID page and usage: an Apple TV's remote buttons (consumer page).
typedef void *(*ArbitraryFn)(uint32_t target, uint32_t page, uint32_t usage, uint32_t direction);
static MouseFn indigoMouse;
static ButtonFn indigoButton;
static KeyFn indigoKey;
static ArbitraryFn indigoArbitrary;

static const uint32_t kTouchScreen = 0x32, kHardware = 0x33, kDown = 1, kUp = 2;

// Only for messages with no arguments: one with any needs objc_msgSend cast to its own types (a variadic cast
// passes them on the stack, where arm64 methods don't look).
#define MSG(obj, sel) ((id(*)(id, SEL))objc_msgSend)(obj, NSSelectorFromString(sel))

// Where Xcode is: the one xcode-select chose (its link, read without running
// it), else /Applications/Xcode.app. Not DEVELOPER_DIR: library validation
// is off (it loads Xcode's private frameworks), so whoever could set this
// process's environment could have it load their code. hmkd starts it with
// a filtered environment that has no DEVELOPER_DIR anyway.
static NSString *developerDir(void) {
  static NSString *dir;
  if (!dir) {
    NSString *chosen = [NSFileManager.defaultManager destinationOfSymbolicLinkAtPath:@"/var/db/xcode_select_link" error:nil];
    NSString *sk = [chosen stringByAppendingPathComponent:@"../SharedFrameworks/SimulatorKit.framework"];
    dir = sk && [NSFileManager.defaultManager fileExistsAtPath:sk] ? chosen : @"/Applications/Xcode.app/Contents/Developer";
  }
  return dir;
}

// Whether the code at path (a framework or binary) is Apple's own, signed by
// Apple, as Xcode's frameworks are: checked before loading it, since library
// validation can't.
static BOOL signedByApple(NSString *path) {
  SecStaticCodeRef code = NULL;
  SecRequirementRef req = NULL;
  BOOL ok = SecStaticCodeCreateWithPath((__bridge CFURLRef)[NSURL fileURLWithPath:path], kSecCSDefaultFlags, &code) == errSecSuccess &&
            SecRequirementCreateWithString(CFSTR("anchor apple"), kSecCSDefaultFlags, &req) == errSecSuccess &&
            SecStaticCodeCheckValidity(code, kSecCSDoNotValidateResources, req) == errSecSuccess;
  if (code) CFRelease(code);
  if (req) CFRelease(req);
  return ok;
}

static id serviceContext(void) {
  static id ctx;
  if (!ctx) {
    ctx = ((id(*)(id, SEL, id, id *))objc_msgSend)(objc_getClass("SimServiceContext"), NSSelectorFromString(@"sharedServiceContextForDeveloperDir:error:"), developerDir(), nil);
  }
  return ctx;
}

static NSArray *allDevices(void) {
  id set = ((id(*)(id, SEL, id *))objc_msgSend)(serviceContext(), NSSelectorFromString(@"defaultDeviceSetWithError:"), nil);
  return [set valueForKey:@"devices"] ?: @[];
}

static id deviceFor(NSString *udid) {
  for (id d in allDevices()) {
    if ([[[d valueForKey:@"UDID"] UUIDString] isEqualToString:udid]) return d;
  }
  return nil;
}

static BOOL booted(id dev) { return [[dev valueForKey:@"state"] integerValue] == 3; }

// An Apple TV: no touch screen, driven by its remote.
static BOOL isTV(id dev) { return [[[dev valueForKey:@"deviceType"] valueForKey:@"productFamily"] isEqual:@"Apple TV"]; }

#pragma mark - Panes

@class Conn;
@class Session;

@interface Pane : NSObject
@property(copy) NSString *pid, *udid;
@property(strong) id device, screen, hid;
@property(strong) CAContext *context;
@property(strong) CALayer *root, *content;
@property(weak) Conn *viewer;
@property CGSize pixels;  // as it's showing (turned, if the device is)
@property double scale;
@property int turn;  // degrees clockwise the picture is turned
// A foldable has two screens: the cover (shown closed) and the larger inner
// one (open). The pane shows whichever is lit.
@property BOOL foldable, inner;
// Where its touches go: 0 for the usual touch screen, else a screen's own
// (SimulatorKit: 0x40000000 | screenID; a foldable's inner screen needs it).
@property uint32_t touchTarget;
// Touches through the device's own digitizer service (dtuhidd, as Xcode 27's
// DeviceHub sends them): nil until the first, or after it failed.
@property(strong) xpc_connection_t digitizer;
// Two fingers' paths without the digitizer service (x, y as shown, t ms),
// for the runner to play when they lift.
@property(strong) NSArray<NSMutableArray *> *fingers;
@property double fingersStart;
// The shown screen's SimScreenProperties.screenID: the display gestures on a
// foldable's inner screen go to, through the runner.
@property uint32_t screenID;
@property(copy) NSString *callbackID;
@property(strong) NSMutableArray<Session *> *sessions;
// An Android Emulator (the daemon drives it by gRPC: internal/emulator): no
// CoreSimulator device. Its frames are written into a file the daemon names
// (RGBA rows), copied into a surface of the pane's own on each emuFrame.
@property BOOL emulator;
@property IOSurfaceRef emuSurface;
@property(copy) NSString *emuPath, *emuName, *emuPlatform;
@property int emuFd;
@property void *emuMem;
@property size_t emuLen;
@property BOOL emuBooted, emuFoldable;
@property double emuHinge;
// A real iPhone (a Device pane, "ios:UDID"; the daemon drives it: device.go).
// Over USB its screen is macOS's capture device for it (CoreMediaIO, as
// QuickTime shows it), named captureName; each frame's own surface is
// shown. Over Wi-Fi, JPEG frames the daemon writes (jpegFrame).
@property(copy) NSString *captureName;
@property(strong) AVCaptureSession *capture;
@property(strong) id captureSink;
@property CVPixelBufferRef captureBuffer;
// A real Android device ("adb:SERIAL"; androiddev.go): scrcpy's H.264
// stream of its screen, which the daemon serves on a Unix socket of the
// device's own, decoded here (AdbStream).
@property(strong) id adbStream;
@end
@implementation Pane
- (void)dealloc {
  if (_emuSurface) CFRelease(_emuSurface);
  if (_captureBuffer) CVPixelBufferRelease(_captureBuffer);
  if (_emuMem) munmap(_emuMem, _emuLen);
  if (_emuFd > 0) close(_emuFd);
}
@end

// A USB device's frames, from its capture session to its pane (on the main queue).
@interface CaptureSink : NSObject <AVCaptureVideoDataOutputSampleBufferDelegate>
@property(weak) Pane *pane;
@end

// An Android device's screen (a Device pane, "adb:SERIAL"): scrcpy's H.264
// stream, as the daemon serves it on the device's Unix socket
// (androiddev.go), decoded with VideoToolbox into IOSurface-backed BGRA
// buffers, each handed to onFrame on the main queue. The stream is
// scrcpy's own framing (doc/develop.md in its repository): the codec id
// (u32), then 12-byte headers, each a session's (its first bit set: a new
// capture, on rotation) or a media packet's (config and key flags, then
// its size), the latter followed by its Annex B data. It connects again
// whenever the connection drops, until stopped.
@interface AdbStream : NSObject
@property(copy) NSString *path;
@property(copy) void (^onFrame)(CVPixelBufferRef buffer);
@property(atomic) BOOL stopped;
@property(atomic) int pending;  // frames handed to the main queue, not yet shown
- (void)start;
- (void)stop;
@end

static BOOL readFull(int fd, uint8_t *buf, size_t n) {
  while (n > 0) {
    ssize_t r = read(fd, buf, n);
    if (r <= 0) return NO;
    buf += r;
    n -= (size_t)r;
  }
  return YES;
}

static uint32_t be32(const uint8_t *b) { return (uint32_t)b[0] << 24 | (uint32_t)b[1] << 16 | (uint32_t)b[2] << 8 | b[3]; }

// Calls f with each NAL unit of an Annex B buffer (without its start code).
static void eachNAL(const uint8_t *b, size_t n, void (^f)(const uint8_t *nal, size_t len)) {
  size_t i = 0, start = SIZE_MAX;
  while (i + 3 <= n) {
    if (b[i] == 0 && b[i + 1] == 0 && b[i + 2] == 1) {
      if (start != SIZE_MAX) {
        size_t end = i;
        while (end > start && b[end - 1] == 0) end--;  // a 4-byte start code's leading zero
        if (end > start) f(b + start, end - start);
      }
      i += 3;
      start = i;
    } else {
      i++;
    }
  }
  if (start != SIZE_MAX && start < n) f(b + start, n - start);
}

@implementation AdbStream {
  int _fd;
  VTDecompressionSessionRef _session;
  CMVideoFormatDescriptionRef _format;
  NSData *_sps, *_pps;
  BOOL _waitKey;
}

- (instancetype)init {
  if ((self = [super init])) _fd = -1;
  return self;
}

- (void)start {
  [NSThread detachNewThreadSelector:@selector(run) toTarget:self withObject:nil];
}

- (void)stop {
  self.stopped = YES;
  @synchronized(self) {
    if (_fd >= 0) shutdown(_fd, SHUT_RDWR);
  }
}

- (void)run {
  while (!self.stopped) {
    int fd = socket(AF_UNIX, SOCK_STREAM, 0);
    struct sockaddr_un addr = {.sun_family = AF_UNIX};
    strlcpy(addr.sun_path, self.path.fileSystemRepresentation, sizeof(addr.sun_path));
    if (fd < 0 || connect(fd, (struct sockaddr *)&addr, sizeof(addr)) != 0) {
      if (fd >= 0) close(fd);
      usleep(1000 * 1000);
      continue;
    }
    @synchronized(self) {
      _fd = fd;
    }
    if (!self.stopped) [self readFrom:fd];
    @synchronized(self) {
      _fd = -1;
    }
    close(fd);
    [self resetDecoder];
    _sps = _pps = nil;
    if (!self.stopped) usleep(500 * 1000);
  }
  [self resetDecoder];
}

- (void)readFrom:(int)fd {
  uint8_t h[12];
  if (!readFull(fd, h, 4) || be32(h) != 0x68323634) return;  // "h264"
  _waitKey = YES;
  while (!self.stopped && readFull(fd, h, 12)) {
    if (h[0] & 0x80) continue;  // a session: the frames' size, which they say themselves
    uint32_t len = be32(h + 8);
    if (len > 64 << 20) return;
    NSMutableData *data = [NSMutableData dataWithLength:len];
    if (len && !readFull(fd, data.mutableBytes, len)) return;
    @autoreleasepool {
      [self packet:data config:(h[0] & 0x40) != 0];
    }
  }
}

- (void)resetDecoder {
  if (_session) {
    VTDecompressionSessionInvalidate(_session);
    CFRelease(_session);
    _session = NULL;
  }
  if (_format) {
    CFRelease(_format);
    _format = NULL;
  }
}

// A new SPS and PPS: a decoder for them.
- (void)configure {
  [self resetDecoder];
  const uint8_t *sets[2] = {_sps.bytes, _pps.bytes};
  size_t sizes[2] = {_sps.length, _pps.length};
  if (CMVideoFormatDescriptionCreateFromH264ParameterSets(kCFAllocatorDefault, 2, sets, sizes, 4, &_format) != noErr) {
    fprintf(stderr, "simulator-host: an Android device's stream has parameter sets VideoToolbox can't use\n");
    _format = NULL;
    return;
  }
  NSDictionary *attrs = @{
    (id)kCVPixelBufferPixelFormatTypeKey : @(kCVPixelFormatType_32BGRA),
    (id)kCVPixelBufferIOSurfacePropertiesKey : @{},
  };
  if (VTDecompressionSessionCreate(kCFAllocatorDefault, _format, NULL, (__bridge CFDictionaryRef)attrs, NULL, &_session) != noErr) {
    fprintf(stderr, "simulator-host: can't decode an Android device's stream\n");
    _session = NULL;
    return;
  }
  VTSessionSetProperty(_session, kVTDecompressionPropertyKey_RealTime, kCFBooleanTrue);
  _waitKey = YES;
}

- (void)packet:(NSData *)data config:(BOOL)config {
  NSMutableData *avcc = [NSMutableData dataWithCapacity:data.length + 16];
  __block NSData *sps = nil, *pps = nil;
  __block BOOL key = NO;
  eachNAL(data.bytes, data.length, ^(const uint8_t *nal, size_t len) {
    int type = nal[0] & 0x1f;
    if (type == 7) sps = [NSData dataWithBytes:nal length:len];
    else if (type == 8) pps = [NSData dataWithBytes:nal length:len];
    else if (type != 9) {  // all but access unit delimiters
      if (type == 5) key = YES;
      uint8_t n[4] = {(uint8_t)(len >> 24), (uint8_t)(len >> 16), (uint8_t)(len >> 8), (uint8_t)len};
      [avcc appendBytes:n length:4];
      [avcc appendBytes:nal length:len];
    }
  });
  if ((sps && ![sps isEqualToData:_sps ?: [NSData data]]) || (pps && ![pps isEqualToData:_pps ?: [NSData data]])) {
    if (sps) _sps = sps;
    if (pps) _pps = pps;
    if (_sps && _pps) [self configure];
  }
  if (config || !avcc.length || !_session) return;
  if (_waitKey && !key) return;
  _waitKey = NO;
  CMBlockBufferRef block = NULL;
  if (CMBlockBufferCreateWithMemoryBlock(kCFAllocatorDefault, NULL, avcc.length, kCFAllocatorDefault, NULL, 0, avcc.length, 0, &block) != noErr) return;
  CMBlockBufferReplaceDataBytes(avcc.bytes, block, 0, avcc.length);
  CMSampleBufferRef sample = NULL;
  size_t size = avcc.length;
  OSStatus st = CMSampleBufferCreateReady(kCFAllocatorDefault, block, _format, 1, 0, NULL, 1, &size, &sample);
  CFRelease(block);
  if (st != noErr) return;
  __weak AdbStream *weakSelf = self;
  st = VTDecompressionSessionDecodeFrameWithOutputHandler(
      _session, sample, 0, NULL, ^(OSStatus status, VTDecodeInfoFlags flags, CVImageBufferRef image, CMTime pts, CMTime dur) {
        AdbStream *s = weakSelf;
        if (!s || status != noErr || !image || s.stopped) return;
        if (s.pending > 2) return;  // the main queue is behind: drop it, the next one's coming
        s.pending = s.pending + 1;
        CVPixelBufferRetain(image);
        dispatch_async(dispatch_get_main_queue(), ^{
          s.pending = s.pending - 1;
          if (!s.stopped && s.onFrame) s.onFrame(image);
          CVPixelBufferRelease(image);
        });
      });
  CFRelease(sample);
  if (st != noErr) _waitKey = YES;  // bad data: start again from a keyframe
}

- (void)dealloc {
  [self resetDecoder];
}
@end

// The surface a pane shows: an emulator's own, else the device screen's framebuffer.
static IOSurfaceRef surfaceOf(Pane *p) {
  if (p.emulator) return p.emuSurface;
  return p.screen ? (__bridge IOSurfaceRef)MSG(p.screen, @"framebufferSurface") : NULL;
}

@interface Conn : NSObject
@property int fd;
@property(strong) dispatch_source_t src, writeSrc;
@property(strong) NSMutableData *buf, *out;
@property BOOL media;
@end
@implementation Conn
@end

// One remote viewer's video of a pane.
@interface Session : NSObject
@property(copy) NSString *sid;
@property(weak) Pane *pane;
@property(weak) Conn *conn;
@property(strong) HammockEncoder *encoder;
@property CFTimeInterval last;  // when a frame was last encoded
@property BOOL scheduled, held, dirty;
@property BOOL lost;  // frames dropped for a backlog: waiting for a keyframe (HammockAdmitFrame)
@end
@implementation Session
@end

// A device's XCTest runner (helpers/simulator/runner): rotation and
// multi-finger gestures, which only an XCTest session may synthesize. Started
// on first use by `xcodebuild test-without-building`; it connects back to a
// socket of ours and takes one JSON command per line, answering each in turn.
typedef void (^RunnerDone)(NSString *error);
@interface Runner : NSObject
@property(copy) NSString *udid, *socketPath;
@property(strong) NSTask *task;
@property int listenFd, fd;
@property(strong) dispatch_source_t acceptSrc, readSrc;
@property(strong) NSMutableData *buf;
@property(strong) NSMutableArray<NSData *> *queued;        // before it's ready
@property(strong) NSMutableArray<RunnerDone> *waiting;    // sent or queued, in order
@property BOOL ready, stopping;
@end
@implementation Runner
@end

// A foldable's guest helper: `xcrun simctl spawn` of hmk-sim-guest, taking
// one command per line on stdin and answering each with OK or ERROR.
@interface Guest : NSObject
@property(copy) NSString *udid;
@property(strong) NSTask *task;
@property(strong) NSFileHandle *in;
@property(strong) NSMutableData *buf;
@property(strong) NSMutableArray<NSString *> *queued;    // before READY
@property(strong) NSMutableArray<RunnerDone> *waiting;  // in order
@property BOOL ready;
@end
@implementation Guest
@end

@interface Host : NSObject
@property(copy) NSString *socketPath;
@property(strong) NSMutableDictionary<NSString *, Pane *> *panes;
@property(strong) NSMutableDictionary<NSString *, Runner *> *runners;  // by udid
// The orientation each foldable was last turned to (by udid), by
// rotateFoldable, which turns left and right from it: kept only in this
// process, so after the host restarts a relative turn starts from portrait.
// (How a screen is drawn turned comes from its uiOrientation instead.)
@property(strong) NSMutableDictionary<NSString *, NSNumber *> *rotations;
// Foldables: each one's hinge angle as last set, and its guest helper
// (helpers/simulator/guest, run inside the device), by udid.
@property(strong) NSMutableDictionary<NSString *, NSNumber *> *hinges;
@property(strong) NSMutableDictionary<NSString *, Guest *> *guests;
@property(strong) NSMutableArray<Conn *> *conns;
@property(strong) dispatch_source_t acceptSrc;
@property NSTimeInterval lonelySince;
@property time_t built;
@end

static Host *gHost;

@implementation Host

- (void)listen {
  [NSFileManager.defaultManager createDirectoryAtPath:self.socketPath.stringByDeletingLastPathComponent withIntermediateDirectories:YES attributes:nil error:nil];
  unlink(self.socketPath.fileSystemRepresentation);
  int fd = socket(AF_UNIX, SOCK_STREAM, 0);
  struct sockaddr_un a = {.sun_family = AF_UNIX};
  strlcpy(a.sun_path, self.socketPath.fileSystemRepresentation, sizeof a.sun_path);
  if (bind(fd, (struct sockaddr *)&a, sizeof a) || listen(fd, 8)) {
    perror("simulator-host: listen");
    exit(1);
  }
  chmod(a.sun_path, 0600);
  self.acceptSrc = dispatch_source_create(DISPATCH_SOURCE_TYPE_READ, fd, 0, dispatch_get_main_queue());
  dispatch_source_set_event_handler(self.acceptSrc, ^{
    int c = accept(fd, NULL, NULL);
    if (c < 0) return;
    // Only hmkd and the Hammock app, by their signatures (helpers/common/
    // peer.h): not anything else of yours, an agent in a pane, past hmkd's
    // checks.
    pid_t peer = 0;
    const char *why = "";
    if (!HammockPeerAllowed(c, HammockPeerDaemon | HammockPeerApp, &peer, &why)) {
      fprintf(stderr, "%s: refused a connection from pid %d\n", getprogname(), peer);
      close(c);
      return;
    }
    fprintf(stderr, "%s: connection from pid %d (%s)\n", getprogname(), peer, why);
    int on = 1;
    setsockopt(c, SOL_SOCKET, SO_NOSIGPIPE, &on, sizeof on);
    fcntl(c, F_SETFL, fcntl(c, F_GETFL) | O_NONBLOCK);
    Conn *conn = [Conn new];
    conn.fd = c;
    conn.buf = [NSMutableData data];
    conn.out = [NSMutableData data];
    conn.src = dispatch_source_create(DISPATCH_SOURCE_TYPE_READ, c, 0, dispatch_get_main_queue());
    __weak Conn *weak = conn;
    dispatch_source_set_event_handler(conn.src, ^{ [self read:weak]; });
    dispatch_resume(conn.src);
    [self.conns addObject:conn];
    self.lonelySince = 0;
    [self send:@{@"t" : @"hello", @"pid" : @(getpid()), @"ids" : self.panes.allKeys, @"built" : @(self.built)} to:conn];
    for (Pane *p in self.panes.allValues) [self send:[self stateOf:p] to:conn];
  });
  dispatch_resume(self.acceptSrc);
  // No clients for ten minutes (the daemon is gone for good): quit. The
  // devices keep running; they belong to CoreSimulator.
  self.lonelySince = NSDate.date.timeIntervalSince1970;
  [NSTimer scheduledTimerWithTimeInterval:30 repeats:YES block:^(NSTimer *timer) {
    if (self.lonelySince && NSDate.date.timeIntervalSince1970 - self.lonelySince > 600) exit(0);
  }];
}

- (void)drop:(Conn *)c {
  if (!c || ![self.conns containsObject:c]) return;
  for (Pane *p in self.panes.allValues) {
    for (Session *s in [p.sessions copy]) {
      if (s.conn == c) [self stopSession:s];
    }
  }
  dispatch_source_cancel(c.src);
  if (c.writeSrc) dispatch_source_cancel(c.writeSrc);
  close(c.fd);
  [self.conns removeObject:c];
  if (!self.conns.count) self.lonelySince = NSDate.date.timeIntervalSince1970;
}

- (void)read:(Conn *)c {
  if (!c) return;
  char buf[65536];
  ssize_t n = read(c.fd, buf, sizeof buf);
  if (n < 0 && (errno == EAGAIN || errno == EINTR)) return;
  if (n <= 0) {
    [self drop:c];
    return;
  }
  [c.buf appendBytes:buf length:n];
  const char *p = (const char *)c.buf.bytes;
  NSUInteger len = c.buf.length, start = 0;
  for (NSUInteger i = 0; i < len; i++) {
    if (p[i] != '\n') continue;
    NSData *line = [NSData dataWithBytes:p + start length:i - start];
    start = i + 1;
    NSDictionary *m = [NSJSONSerialization JSONObjectWithData:line options:0 error:nil];
    if ([m isKindOfClass:NSDictionary.class]) [self handle:m from:c];
  }
  [c.buf replaceBytesInRange:NSMakeRange(0, start) withBytes:NULL length:0];
}

- (void)send:(NSDictionary *)msg to:(Conn *)c {
  if (!c || c.media || ![self.conns containsObject:c]) return;
  [c.out appendData:[NSJSONSerialization dataWithJSONObject:msg options:0 error:nil]];
  [c.out appendBytes:"\n" length:1];
  if (c.out.length > 64 << 20) {
    [self drop:c];
    return;
  }
  [self flush:c];
}

- (void)flush:(Conn *)c {
  while (c.out.length) {
    ssize_t w = write(c.fd, c.out.bytes, c.out.length);
    if (w < 0 && errno == EINTR) continue;
    if (w < 0 && errno == EAGAIN) break;
    if (w <= 0) {
      [self drop:c];
      return;
    }
    [c.out replaceBytesInRange:NSMakeRange(0, w) withBytes:NULL length:0];
  }
  if (c.out.length && !c.writeSrc) {
    c.writeSrc = dispatch_source_create(DISPATCH_SOURCE_TYPE_WRITE, c.fd, 0, dispatch_get_main_queue());
    __weak Conn *weak = c;
    dispatch_source_set_event_handler(c.writeSrc, ^{ if (weak) [self flush:weak]; });
    dispatch_resume(c.writeSrc);
  } else if (!c.out.length && c.writeSrc) {
    dispatch_source_cancel(c.writeSrc);
    c.writeSrc = nil;
    [self resumeLost:c];
  }
}

// The connection caught up: viewers whose frames were dropped (HammockAdmitFrame)
// start again from a keyframe now, not when the screen next changes.
- (void)resumeLost:(Conn *)c {
  for (Pane *p in self.panes.allValues) {
    for (Session *s in p.sessions) {
      if (s.conn != c || !s.lost || s.held) continue;
      [s.encoder requestKeyframe];
      [self encode:s];
    }
  }
}

- (void)broadcast:(NSDictionary *)msg {
  for (Conn *c in [self.conns copy]) [self send:msg to:c];
}

- (NSDictionary *)stateOf:(Pane *)p {
  if (p.emulator) {
    CGFloat s = p.scale ?: 1;
    return @{@"t" : @"state", @"id" : p.pid, @"udid" : p.udid ?: @"", @"name" : p.emuName ?: @"", @"booted" : @(p.emuBooted),
             @"w" : @(p.pixels.width / s), @"h" : @(p.pixels.height / s), @"scale" : @(s), @"platform" : p.emuPlatform ?: @"Android",
             @"foldable" : @(p.emuFoldable), @"hinge" : @(p.emuHinge)};
  }
  id dev = p.device ?: deviceFor(p.udid);
  CGFloat s = p.scale ?: 1;
  NSMutableDictionary *m = [@{@"t" : @"state", @"id" : p.pid, @"udid" : p.udid ?: @"", @"name" : [dev valueForKey:@"name"] ?: @"",
                              @"booted" : (dev && booted(dev)) ? @YES : @NO, @"w" : @(p.pixels.width / s), @"h" : @(p.pixels.height / s),
                              @"scale" : @(s)} mutableCopy];
  // The device's frame, as DeviceHub draws it: the shown screen's own (a
  // foldable's screens each have one), else the device type's.
  id type = [dev valueForKey:@"deviceType"];
  id props = p.screen ? MSG(p.screen, @"screenProperties") : nil;
  NSString *chromeID = (props ? MSG(props, @"chromeIdentifier") : nil) ?: [type valueForKey:@"chromeIdentifier"];
  if (chromeID.length) {
    NSString *dir = [NSString stringWithFormat:@"/Library/Developer/DeviceKit/Chrome/%@.devicechrome/Contents/Resources", chromeID.pathExtension];
    if ([NSFileManager.defaultManager fileExistsAtPath:[dir stringByAppendingPathComponent:@"chrome.json"]]) m[@"chrome"] = dir;
  }
  // The screen's shape: its own mask, a PDF in the device type's bundle.
  NSString *maskID = props ? MSG(props, @"framebufferMaskIdentifier") : nil;
  NSString *own = maskID.length ? [NSString stringWithFormat:@"%@/Contents/Resources/%@.pdf", [type valueForKey:@"bundlePath"], maskID] : nil;
  NSURL *mask = [type valueForKey:@"framebufferMaskURL"];
  if (own && [NSFileManager.defaultManager fileExistsAtPath:own]) m[@"mask"] = own;
  else if (mask.path) m[@"mask"] = mask.path;
  if (p.foldable) {
    m[@"foldable"] = @YES;
    m[@"hinge"] = self.hinges[p.udid] ?: @0;
  }
  if (dev) m[@"platform"] = isTV(dev) ? @"tvOS" : @"iOS";
  return m;
}

#pragma mark Devices

// The device's screens: display ports with a framebuffer (two on a foldable).
static NSArray *screensOf(id dev) {
  NSMutableArray *out = [NSMutableArray array];
  for (id port in MSG([dev valueForKey:@"io"], @"ioPorts")) {
    id desc = MSG(port, @"descriptor");
    if (![desc conformsToProtocol:objc_getProtocol("SimDisplayIOSurfaceRenderable")]) continue;
    if (MSG(desc, @"framebufferSurface")) [out addObject:desc];
  }
  return out;
}

static double area(id screen) {
  IOSurfaceRef s = (__bridge IOSurfaceRef)MSG(screen, @"framebufferSurface");
  return s ? (double)IOSurfaceGetWidth(s) * IOSurfaceGetHeight(s) : 0;
}

// How much of a screen is lit, from a grid of samples: a foldable's other
// screen is black.
static double lit(id screen) {
  IOSurfaceRef s = (__bridge IOSurfaceRef)MSG(screen, @"framebufferSurface");
  if (!s || IOSurfaceGetBytesPerElement(s) != 4) return 0;
  IOSurfaceLock(s, kIOSurfaceLockReadOnly, NULL);
  const uint8_t *base = IOSurfaceGetBaseAddress(s);
  size_t w = IOSurfaceGetWidth(s), h = IOSurfaceGetHeight(s), row = IOSurfaceGetBytesPerRow(s);
  int on = 0, n = 0;
  for (int i = 1; i < 16; i++) {
    for (int j = 1; j < 16; j++, n++) {
      const uint8_t *px = base + (h * j / 16) * row + (w * i / 16) * 4;
      if (px[0] > 8 || px[1] > 8 || px[2] > 8) on++;
    }
  }
  IOSurfaceUnlock(s, kIOSurfaceLockReadOnly, NULL);
  return (double)on / n;
}

// The screen to show: the only one, or the lit one of a foldable's two
// (both dark, as while the device sleeps: the one already shown).
- (id)screenFor:(Pane *)p device:(id)dev {
  NSArray *screens = screensOf(dev);
  p.foldable = screens.count > 1;
  if (screens.count < 2) return screens.firstObject;
  id best = nil;
  double most = 0.02;
  for (id s in screens) {
    double l = lit(s);
    if (l > most) best = s, most = l;
  }
  if (best) return best;
  for (id s in screens) {
    if (s == p.screen) return s;
  }
  // The cover: the smaller.
  return [screens sortedArrayUsingComparator:^NSComparisonResult(id a, id b) { return area(a) < area(b) ? NSOrderedAscending : NSOrderedDescending; }].firstObject;
}

// A foldable after its hinge moved: show the screen that's now lit.
- (void)recheckScreens:(NSString *)udid {
  for (Pane *p in self.panes.allValues) {
    if (![p.udid isEqualToString:udid] || !p.device || !p.foldable) continue;
    id screen = [self screenFor:p device:p.device];
    if (screen && screen != p.screen) [self attach:p screen:screen];
  }
}

- (void)open:(NSString *)pid udid:(NSString *)udid {
  Pane *p = self.panes[pid];
  if (p && [p.udid isEqualToString:udid] && p.screen) return;
  if (p) [self teardown:p];
  p = [self makePane:pid];
  p.udid = udid;
  [self connect:p attempt:0];
}

// A pane with its own layer context, for viewers to show.
- (Pane *)makePane:(NSString *)pid {
  Pane *p = [Pane new];
  p.pid = pid;
  self.panes[pid] = p;
  p.context = [CAContext contextWithCGSConnection:CGSMainConnectionID() options:@{}];
  p.root = [CALayer layer];
  p.root.anchorPoint = CGPointZero;
  p.root.geometryFlipped = YES;
  p.content = [CALayer layer];
  p.content.anchorPoint = CGPointZero;
  p.content.contentsGravity = kCAGravityResize;
  [p.root addSublayer:p.content];
  p.context.layer = p.root;
  return p;
}

#pragma mark Emulators

// An Android Emulator's pane, or news of it (emuOpen again): its name,
// platform, density (scale), whether it's booted, and the file its frames
// are written to.
- (void)emuOpen:(NSDictionary *)m {
  NSString *pid = m[@"id"] ?: @"";
  Pane *p = self.panes[pid];
  if (p && !p.emulator) {
    [self teardown:p];
    p = nil;
  }
  if (!p) {
    p = [self makePane:pid];
    p.emulator = YES;
  }
  p.udid = m[@"udid"] ?: @"";
  p.emuName = m[@"name"] ?: @"";
  p.emuPlatform = m[@"platform"] ?: @"Android";
  p.scale = MAX([m[@"scale"] doubleValue], 0.5);
  p.emuBooted = [m[@"booted"] boolValue];
  p.emuFoldable = [m[@"foldable"] boolValue];
  p.emuHinge = [m[@"hinge"] doubleValue];
  NSString *path = m[@"path"] ?: @"";
  if (path.length && ![path isEqualToString:p.emuPath ?: @""]) {
    if (p.emuMem) munmap(p.emuMem, p.emuLen);
    if (p.emuFd > 0) close(p.emuFd);
    p.emuMem = NULL;
    p.emuFd = open(path.fileSystemRepresentation, O_RDONLY);
    struct stat st;
    if (p.emuFd > 0 && fstat(p.emuFd, &st) == 0 && st.st_size > 0) {
      void *mem = mmap(NULL, (size_t)st.st_size, PROT_READ, MAP_SHARED, p.emuFd, 0);
      if (mem != MAP_FAILED) {
        p.emuMem = mem;
        p.emuLen = (size_t)st.st_size;
      }
    }
    if (!p.emuMem) fprintf(stderr, "simulator-host: can't map %s\n", path.fileSystemRepresentation);
    p.emuPath = path;
  }
  // A real device: live over USB, else JPEG frames (jpegFrame).
  if ([p.udid hasPrefix:@"ios:"]) [self capture:p name:m[@"capture"]];
  // An Android device: scrcpy's stream, else screenshots (jpegFrame).
  if ([p.udid hasPrefix:@"adb:"]) [self adbStream:p path:m[@"stream"]];
  [self broadcast:[self stateOf:p]];
  if (p.viewer) [self sendLayer:p];
}

// A new frame in an emulator's file (w×h RGBA): copied into the pane's
// surface (BGRA, as layers and the encoder take it), a new one if its size
// changed (a rotation).
- (void)emuFrame:(Pane *)p w:(int)w h:(int)h {
  if (!p.emulator || !p.emuMem || w <= 0 || h <= 0 || (size_t)w * h * 4 > p.emuLen) return;
  BOOL fresh = NO;
  if (!p.emuSurface || (int)IOSurfaceGetWidth(p.emuSurface) != w || (int)IOSurfaceGetHeight(p.emuSurface) != h) {
    IOSurfaceRef s = IOSurfaceCreate((__bridge CFDictionaryRef) @{
      (id)kIOSurfaceWidth : @(w), (id)kIOSurfaceHeight : @(h), (id)kIOSurfaceBytesPerElement : @4,
      (id)kIOSurfacePixelFormat : @(kCVPixelFormatType_32BGRA)
    });
    if (!s) return;
    if (p.emuSurface) CFRelease(p.emuSurface);
    p.emuSurface = s;
    fresh = YES;
  }
  IOSurfaceLock(p.emuSurface, 0, NULL);
  vImage_Buffer src = {.data = p.emuMem, .width = (vImagePixelCount)w, .height = (vImagePixelCount)h, .rowBytes = (size_t)w * 4};
  vImage_Buffer dst = {.data = IOSurfaceGetBaseAddress(p.emuSurface), .width = (vImagePixelCount)w, .height = (vImagePixelCount)h,
                       .rowBytes = IOSurfaceGetBytesPerRow(p.emuSurface)};
  const uint8_t rgbaToBGRA[4] = {2, 1, 0, 3};
  vImagePermuteChannels_ARGB8888(&src, &dst, rgbaToBGRA, kvImageNoFlags);
  IOSurfaceUnlock(p.emuSurface, 0, NULL);
  if (fresh) [self showSurface:p];
  else [p.content setContentsChanged];
  for (Session *s in p.sessions) [self frameFor:s];
}

#pragma mark Real devices

// Shows a frame whose surface is new (a capture's, from its pool): the
// layer takes it, and remote viewers get it.
- (void)showFrame:(Pane *)p surface:(IOSurfaceRef)s buffer:(CVPixelBufferRef)buffer {
  if (!s) return;
  CFRetain(s);
  if (p.emuSurface) CFRelease(p.emuSurface);
  p.emuSurface = s;
  if (buffer) CVPixelBufferRetain(buffer);
  if (p.captureBuffer) CVPixelBufferRelease(p.captureBuffer);
  p.captureBuffer = buffer;  // keeps its surface out of the pool while it shows
  [self showSurface:p];
  for (Session *ses in p.sessions) [self frameFor:ses];
}

// A JPEG frame of a real device's screen (over Wi-Fi), drawn into the
// pane's own surface.
- (void)jpegFrame:(Pane *)p path:(NSString *)path {
  if (!p.emulator || p.capture) return;
  CGImageSourceRef src = CGImageSourceCreateWithURL((__bridge CFURLRef)[NSURL fileURLWithPath:path], NULL);
  if (!src) return;
  CGImageRef img = CGImageSourceCreateImageAtIndex(src, 0, NULL);
  CFRelease(src);
  if (!img) return;
  size_t w = CGImageGetWidth(img), h = CGImageGetHeight(img);
  BOOL fresh = NO;
  if (!p.emuSurface || p.captureBuffer || IOSurfaceGetWidth(p.emuSurface) != w || IOSurfaceGetHeight(p.emuSurface) != h) {
    IOSurfaceRef s = IOSurfaceCreate((__bridge CFDictionaryRef) @{
      (id)kIOSurfaceWidth : @(w), (id)kIOSurfaceHeight : @(h), (id)kIOSurfaceBytesPerElement : @4,
      (id)kIOSurfacePixelFormat : @(kCVPixelFormatType_32BGRA)
    });
    if (!s) {
      CGImageRelease(img);
      return;
    }
    if (p.emuSurface) CFRelease(p.emuSurface);
    if (p.captureBuffer) CVPixelBufferRelease(p.captureBuffer);
    p.captureBuffer = NULL;
    p.emuSurface = s;
    fresh = YES;
  }
  IOSurfaceLock(p.emuSurface, 0, NULL);
  CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
  CGContextRef ctx = CGBitmapContextCreate(IOSurfaceGetBaseAddress(p.emuSurface), w, h, 8, IOSurfaceGetBytesPerRow(p.emuSurface), cs,
                                           kCGImageAlphaPremultipliedFirst | kCGBitmapByteOrder32Little);
  if (ctx) {
    CGContextDrawImage(ctx, CGRectMake(0, 0, w, h), img);
    CGContextRelease(ctx);
  }
  CGColorSpaceRelease(cs);
  IOSurfaceUnlock(p.emuSurface, 0, NULL);
  CGImageRelease(img);
  if (fresh) [self showSurface:p];
  else [p.content setContentsChanged];
  for (Session *s in p.sessions) [self frameFor:s];
}

// Shows an Android device's screen from scrcpy's stream on the daemon's
// socket at path (AdbStream); nil or empty: stop.
- (void)adbStream:(Pane *)p path:(NSString *)path {
  AdbStream *s = p.adbStream;
  if (s && [s.path isEqualToString:path ?: @""]) return;
  [s stop];
  p.adbStream = nil;
  if (!path.length) return;
  s = [AdbStream new];
  s.path = path;
  __weak Pane *wp = p;
  __weak AdbStream *ws = s;
  s.onFrame = ^(CVPixelBufferRef buffer) {
    Pane *pane = wp;
    if (!pane || pane.adbStream != ws || self.panes[pane.pid] != pane) return;
    [self showFrame:pane surface:CVPixelBufferGetIOSurface(buffer) buffer:buffer];
  };
  p.adbStream = s;
  [s start];
}

// Shows a USB iPhone's screen live, as macOS offers it to QuickTime: a
// capture device of its own once screen capture devices are allowed
// (CoreMediaIO). It's found by the device's name. Needs camera access
// (macOS asks once). name nil: stop.
- (void)capture:(Pane *)p name:(NSString *)name {
  if ([name ?: @"" isEqualToString:p.captureName ?: @""] && (p.capture || !name.length)) return;
  [self stopCapture:p];
  p.captureName = name;
  if (!name.length) return;
  static dispatch_once_t once;
  dispatch_once(&once, ^{
    CMIOObjectPropertyAddress prop = {kCMIOHardwarePropertyAllowScreenCaptureDevices, kCMIOObjectPropertyScopeGlobal,
                                      kCMIOObjectPropertyElementMain};
    UInt32 allow = 1;
    CMIOObjectSetPropertyData(kCMIOObjectSystemObject, &prop, 0, NULL, sizeof(allow), &allow);
  });
  [AVCaptureDevice requestAccessForMediaType:AVMediaTypeVideo
                           completionHandler:^(BOOL granted) {
                             dispatch_async(dispatch_get_main_queue(), ^{
                               if (!granted) {
                                 fprintf(stderr, "simulator-host: no camera access: can't show a USB device's screen\n");
                                 return;
                               }
                               [self startCapture:p name:name attempt:0];
                             });
                           }];
}

- (void)startCapture:(Pane *)p name:(NSString *)name attempt:(int)attempt {
  if (self.panes[p.pid] != p || ![p.captureName isEqualToString:name] || p.capture) return;
  AVCaptureDeviceDiscoverySession *ds =
      [AVCaptureDeviceDiscoverySession discoverySessionWithDeviceTypes:@[ AVCaptureDeviceTypeExternal ]
                                                             mediaType:AVMediaTypeMuxed
                                                              position:AVCaptureDevicePositionUnspecified];
  AVCaptureDevice *dev = nil;
  NSMutableArray *ios = [NSMutableArray array];
  for (AVCaptureDevice *d in ds.devices) {
    if (![d.modelID containsString:@"iOS"]) continue;
    [ios addObject:d];
    if ([d.localizedName isEqualToString:name]) dev = d;
  }
  if (!dev && ios.count == 1) dev = ios.firstObject;
  if (!dev) {
    // It appears a moment after screen capture devices are allowed, or it's plugged in.
    if (attempt < 30) {
      dispatch_after(dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC), dispatch_get_main_queue(), ^{
        [self startCapture:p name:name attempt:attempt + 1];
      });
    }
    return;
  }
  NSError *err = nil;
  AVCaptureDeviceInput *in = [AVCaptureDeviceInput deviceInputWithDevice:dev error:&err];
  if (!in) {
    fprintf(stderr, "simulator-host: can't capture %s: %s\n", name.UTF8String, err.localizedDescription.UTF8String);
    return;
  }
  AVCaptureSession *s = [AVCaptureSession new];
  [s addInput:in];
  AVCaptureVideoDataOutput *out = [AVCaptureVideoDataOutput new];
  out.videoSettings = @{(id)kCVPixelBufferPixelFormatTypeKey : @(kCVPixelFormatType_32BGRA)};
  out.alwaysDiscardsLateVideoFrames = YES;
  CaptureSink *sink = [CaptureSink new];
  sink.pane = p;
  [out setSampleBufferDelegate:sink queue:dispatch_queue_create("device-capture", DISPATCH_QUEUE_SERIAL)];
  [s addOutput:out];
  p.capture = s;
  p.captureSink = sink;
  dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
    [s startRunning];
  });
}

- (void)stopCapture:(Pane *)p {
  AVCaptureSession *s = p.capture;
  p.capture = nil;
  p.captureSink = nil;
  p.captureName = nil;
  if (s) {
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
      [s stopRunning];
    });
  }
}

// Boots the device if it needs it, then attaches to its screen and HID.
- (void)connect:(Pane *)p attempt:(int)attempt {
  if (self.panes[p.pid] != p) return;
  id dev = deviceFor(p.udid);
  p.device = dev;
  if (!dev) {
    [self broadcast:[self stateOf:p]];
    return;
  }
  if (!booted(dev)) {
    if (attempt == 0) {
      NSTask *t = [NSTask launchedTaskWithLaunchPath:@"/usr/bin/xcrun" arguments:@[ @"simctl", @"boot", p.udid ]];
      (void)t;
    }
    [self broadcast:[self stateOf:p]];
    if (attempt < 120) {
      dispatch_after(dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC), dispatch_get_main_queue(), ^{ [self connect:p attempt:attempt + 1]; });
    }
    return;
  }
  id screen = [self screenFor:p device:dev];
  if (!screen) {
    // Booted, but the display isn't up yet.
    if (attempt < 120) {
      dispatch_after(dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC / 2), dispatch_get_main_queue(), ^{ [self connect:p attempt:attempt + 1]; });
    }
    return;
  }
  NSError *err = nil;
  p.hid = ((id(*)(id, SEL, id, NSError **))objc_msgSend)([objc_getClass("_TtC12SimulatorKit24SimDeviceLegacyHIDClient") alloc],
                                                         NSSelectorFromString(@"initWithDevice:error:"), dev, &err);
  if (!p.hid) fprintf(stderr, "simulator-host: no HID for %s: %s\n", p.udid.UTF8String, err.description.UTF8String);
  // Now, not on the first touch: while dtuhidd starts using it, the first
  // input it's sent can be lost.
  [self digitizerFor:p];
  // A foldable's hinge, until it's set: as its lit screen says.
  if (p.foldable && !self.hinges[p.udid]) self.hinges[p.udid] = @([self isInner:screen of:dev] ? 180 : 0);
  [self attach:p screen:screen];
}

- (BOOL)isInner:(id)screen of:(id)dev {
  NSArray *screens = screensOf(dev);
  if (screens.count < 2) return NO;
  for (id s in screens) {
    if (area(s) > area(screen)) return NO;
  }
  return YES;
}

// Shows a screen in the pane, following its frames.
- (void)attach:(Pane *)p screen:(id)screen {
  [self forgetScreen:p];
  p.screen = screen;
  p.inner = p.foldable && [self isInner:screen of:p.device];
  id screenProps = MSG(screen, @"screenProperties");
  uint32_t sid = screenProps ? (uint32_t)((long (*)(id, SEL))objc_msgSend)(screenProps, NSSelectorFromString(@"screenID")) : 0;
  p.touchTarget = p.foldable && sid ? (0x40000000u | sid) : 0;
  p.screenID = sid;
  [self showSurface:p];
  p.callbackID = NSUUID.UUID.UUIDString;
  NSUUID *uuid = [[NSUUID alloc] initWithUUIDString:p.callbackID];
  __weak Pane *wp = p;
  // New frames update the surface in place; a new surface (rotation) swaps it.
  void (^frame)(void) = ^{
    dispatch_async(dispatch_get_main_queue(), ^{
      [wp.content setContentsChanged];
      for (Session *s in wp.sessions) [gHost frameFor:s];
    });
  };
  void (^surfaces)(void) = ^{
    dispatch_async(dispatch_get_main_queue(), ^{ if (wp) [gHost showSurface:wp]; });
  };
  void (^props)(void) = ^{
    dispatch_async(dispatch_get_main_queue(), ^{ if (wp) [gHost showSurface:wp]; });  // its orientation, say
  };
  if ([screen respondsToSelector:NSSelectorFromString(@"registerScreenCallbacksWithUUID:callbackQueue:frameCallback:surfacesChangedCallback:propertiesChangedCallback:")]) {
    ((void(*)(id, SEL, id, id, id, id, id))objc_msgSend)(screen, NSSelectorFromString(@"registerScreenCallbacksWithUUID:callbackQueue:frameCallback:surfacesChangedCallback:propertiesChangedCallback:"),
                                                        uuid, dispatch_get_main_queue(), frame, surfaces, props);
  } else {
    ((void(*)(id, SEL, id, id))objc_msgSend)(screen, NSSelectorFromString(@"registerCallbackWithUUID:damageRectanglesCallback:"), uuid, ^(id rects) { frame(); });
    ((void(*)(id, SEL, id, id))objc_msgSend)(screen, NSSelectorFromString(@"registerCallbackWithUUID:ioSurfacesChangeCallback:"), uuid, ^(id s) { surfaces(); });
  }
  [self broadcast:[self stateOf:p]];
  if (p.viewer) [self sendLayer:p];
}

// Stops following a pane's screen, but only while its device is booted. A
// device that's shut down or deleted (by simctl, an agent, or a shutdown
// racing a close) takes its screen's remote proxy with it, and messaging
// that proxy may crash inside SimulatorKit: there's nothing left to unregister from. The device's state
// (a local SimDevice, safe to read) catches up a moment after a shutdown, so
// this narrows the window for shutdowns from outside Hammock rather than
// closing it; the daemon's own shutdown waits for the close (barrier).
- (void)forgetScreen:(Pane *)p {
  if (!p.callbackID || !p.screen) return;
  NSUUID *uuid = [[NSUUID alloc] initWithUUIDString:p.callbackID];
  p.callbackID = nil;
  if (!p.device || !booted(p.device)) return;
  if ([p.screen respondsToSelector:NSSelectorFromString(@"unregisterScreenCallbacksWithUUID:")]) {
    ((void(*)(id, SEL, id))objc_msgSend)(p.screen, NSSelectorFromString(@"unregisterScreenCallbacksWithUUID:"), uuid);
  }
}

- (void)showSurface:(Pane *)p {
  IOSurfaceRef s = surfaceOf(p);
  if (!s) return;
  CGSize native = CGSizeMake(IOSurfaceGetWidth(s), IOSurfaceGetHeight(s));
  // Phones and tablets are 3x or 2x; points keep the layer the device's size.
  // An Apple TV says its own (2 for 4K, 1 at 1080p: 1920×1080 points either way).
  double scale = MIN(native.width, native.height) >= 1000 ? 3 : 2;
  if (p.device && isTV(p.device)) scale = MAX([[[p.device valueForKey:@"deviceType"] valueForKey:@"mainScreenScale"] doubleValue], 1);
  if (p.emulator) scale = p.scale ?: 1;  // its density, from the daemon (points are dp)
  int turn = [self rotationOf:p];
  // As it's showing: turned on its side, the picture is landscape.
  CGSize px = turn % 180 ? CGSizeMake(native.height, native.width) : native;
  BOOL changed = !CGSizeEqualToSize(px, p.pixels) || turn != p.turn;
  p.pixels = px;
  p.scale = scale;
  p.turn = turn;
  [CATransaction begin];
  [CATransaction setDisableActions:YES];
  p.root.frame = CGRectMake(0, 0, px.width / scale, px.height / scale);
  // Turned about its centre (the root's y runs down, so positive is clockwise).
  p.content.bounds = CGRectMake(0, 0, native.width / scale, native.height / scale);
  p.content.anchorPoint = CGPointMake(0.5, 0.5);
  p.content.position = CGPointMake(px.width / scale / 2, px.height / scale / 2);
  p.content.affineTransform = CGAffineTransformMakeRotation(turn * M_PI / 180);
  p.content.contents = (__bridge id)s;
  [CATransaction commit];
  for (Session *ses in p.sessions) ses.encoder.rotation = turn;
  if (changed) [self broadcast:[self stateOf:p]];
}

- (void)teardown:(Pane *)p {
  [self stopCapture:p];
  [self adbStream:p path:nil];
  for (Session *s in p.sessions) [s.encoder invalidate];
  [p.sessions removeAllObjects];
  [self forgetScreen:p];
  p.screen = nil;
  p.hid = nil;
  if (p.digitizer) xpc_connection_cancel(p.digitizer);
  p.digitizer = nil;
  p.context.layer = nil;
  [self.panes removeObjectForKey:p.pid];
  for (Pane *other in self.panes.allValues) {
    if ([other.udid isEqualToString:p.udid]) return;
  }
  [self stopRunner:self.runners[p.udid ?: @""] error:@"the simulator pane closed"];
  [self stopGuest:self.guests[p.udid ?: @""] error:@"the simulator pane closed"];
}

- (void)sendLayer:(Pane *)p {
  [self send:@{@"t" : @"layer", @"id" : p.pid, @"ctx" : @(p.context.contextId)} to:p.viewer];
}

#pragma mark Input

- (void)sendHID:(Pane *)p message:(void *)msg {
  if (!p.hid || !msg) {
    free(msg);
    return;
  }
  id hid = p.hid;
  __weak Pane *wp = p;
  ((void(*)(id, SEL, void *, BOOL, id, id))objc_msgSend)(hid, NSSelectorFromString(@"sendWithMessage:freeWhenDone:completionQueue:completion:"), msg, YES,
                                                        dispatch_get_main_queue(), ^(NSError *e) {
    if (!e) return;
    fprintf(stderr, "simulator-host: HID: %s\n", e.description.UTF8String);
    Pane *p = wp;
    if (p && p.hid == hid) [self reconnectInput:p];
  });
}

// The device was booted again behind the pane's back (by Xcode, say): the
// HID client's port died with the old boot, so every touch fails
// (machPortInvalid). Makes a new client, and follows the new boot's screen.
// The first touch that failed is lost; the next one goes through.
- (void)reconnectInput:(Pane *)p {
  p.hid = nil;
  if (p.digitizer) xpc_connection_cancel(p.digitizer);  // the old boot's
  p.digitizer = nil;
  if (self.panes[p.pid] != p || !p.device || !booted(p.device)) return;
  NSError *err = nil;
  p.hid = ((id(*)(id, SEL, id, NSError **))objc_msgSend)([objc_getClass("_TtC12SimulatorKit24SimDeviceLegacyHIDClient") alloc],
                                                         NSSelectorFromString(@"initWithDevice:error:"), p.device, &err);
  if (!p.hid) fprintf(stderr, "simulator-host: no HID for %s: %s\n", p.udid.UTF8String, err.description.UTF8String);
  if (p.screen && ![screensOf(p.device) containsObject:p.screen]) {
    // The old boot's screen proxy is gone: don't message it to unregister.
    p.callbackID = nil;
    id screen = [self screenFor:p device:p.device];
    if (screen) [self attach:p screen:screen];
  }
}

// How far the picture turns: the screen's interface orientation, as the
// device reports it (SimScreenProperties.uiOrientation: 1 portrait, 2 upside
// down, 3 and 4 landscape). The framebuffer itself never turns. Each screen
// reports its own (a foldable's inner screen sits a quarter turn round).
- (int)rotationOf:(Pane *)p {
  if (!p.screen) return 0;
  id props = MSG(p.screen, @"screenProperties");
  long o = props ? ((long (*)(id, SEL))objc_msgSend)(props, NSSelectorFromString(@"uiOrientation")) : 1;
  switch (o) {
    case 2: return 180;
    case 3: return 90;
    case 4: return 270;
    default: return 0;
  }
}

// Re-reads a device's screens as a rotation settles.
- (void)refreshSoon:(NSString *)udid {
  static const double after[] = {0.2, 0.6, 1.2};
  for (int i = 0; i < 3; i++) {
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(after[i] * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
      for (Pane *p in gHost.panes.allValues) {
        if ([p.udid isEqualToString:udid] && p.screen) [gHost showSurface:p];
      }
    });
  }
}

// A point as it's showing (0–1, y down) in the device's own portrait.
static CGPoint unturn(CGPoint q, int turn) {
  switch (turn) {
    case 90: return CGPointMake(q.y, 1 - q.x);
    case 180: return CGPointMake(1 - q.x, 1 - q.y);
    case 270: return CGPointMake(1 - q.y, q.x);
    default: return q;
  }
}

// The device's digitizer service: dtuhidd in the device, reached by XPC from
// the host (the sim2host calls are libxpc's, private). DeviceHub's route on
// Xcode 27, which takes two fingers; CoreSimulator 1155+ may ignore legacy
// Indigo touches for a whole boot. Nil when the device doesn't offer it.
static NSString *const kDigitizerService = @"com.apple.coredevice.feature.remote.hid.digitizer";
- (xpc_connection_t)digitizerFor:(Pane *)p {
  // Not an Apple TV (no touch screen; its remote is Indigo's), nor a
  // foldable: dtuhidd drops its connection (Indigo takes its touches, and
  // the runner its pinches).
  if (p.digitizer || !p.device || isTV(p.device) || p.foldable) return p.digitizer;
  typedef xpc_object_t (*EndpointFn)(mach_port_t, uint64_t, uint64_t);
  typedef void (*EnableFn)(xpc_connection_t);
  static EndpointFn endpointFor;
  static EnableFn sim2host;
  static dispatch_once_t once;
  dispatch_once(&once, ^{
    endpointFor = (EndpointFn)dlsym(RTLD_DEFAULT, "xpc_endpoint_create_mach_port_4sim");
    sim2host = (EnableFn)dlsym(RTLD_DEFAULT, "xpc_connection_enable_sim2host_4sim");
  });
  if (!endpointFor || !sim2host || ![p.device respondsToSelector:NSSelectorFromString(@"lookup:error:")]) return nil;
  NSError *err = nil;
  mach_port_t port = ((mach_port_t(*)(id, SEL, NSString *, NSError **))objc_msgSend)(p.device, NSSelectorFromString(@"lookup:error:"), kDigitizerService, &err);
  if (port == MACH_PORT_NULL) return nil;
  xpc_object_t endpoint = endpointFor(port, 0, 0);
  if (!endpoint) return nil;
  xpc_connection_t c = xpc_connection_create_from_endpoint((xpc_endpoint_t)endpoint);
  if (!c) return nil;
  sim2host(c);  // else dtuhidd sees the connection but none of its messages
  __weak Pane *wp = p;
  xpc_connection_set_event_handler(c, ^(xpc_object_t e) {
    if (xpc_get_type(e) != XPC_TYPE_ERROR) return;
    dispatch_async(dispatch_get_main_queue(), ^{
      Pane *p = wp;
      if (p.digitizer != c) return;
      fprintf(stderr, "simulator-host: %s: the digitizer service went away\n", p.udid.UTF8String);
      p.digitizer = nil;  // the next touch tries again, or Indigo
    });
  });
  xpc_connection_set_target_queue(c, dispatch_get_main_queue());
  xpc_connection_resume(c);
  fprintf(stderr, "simulator-host: %s: touches through the digitizer service\n", p.udid.UTF8String);
  p.digitizer = c;
  return c;
}

// One message to the digitizer service: NO if the device hasn't one.
- (BOOL)digitizer:(Pane *)p send:(const char *)type payload:(xpc_object_t)payload {
  xpc_connection_t c = [self digitizerFor:p];
  if (!c) return NO;
  xpc_object_t msg = xpc_dictionary_create(NULL, NULL, 0);
  xpc_dictionary_set_string(msg, "messageType", type);
  xpc_dictionary_set_bool(msg, "isBarrier", false);
  xpc_dictionary_set_string(msg, "featureIdentifier", kDigitizerService.UTF8String);
  xpc_dictionary_set_value(msg, "payload", payload);
  xpc_connection_send_message(c, msg);
  return YES;
}

// A keyboard key, down (1) or up (2), through the digitizer service.
- (BOOL)digitizer:(Pane *)p key:(uint32_t)usage state:(uint64_t)state {
  if (![self digitizerFor:p]) return NO;
  xpc_object_t d = xpc_dictionary_create(NULL, NULL, 0);
  xpc_dictionary_set_uint64(d, "usageCode", usage);
  xpc_dictionary_set_uint64(d, "state", state);
  return [self digitizer:p send:"IndigoKeyboardButtonEvent" payload:d];
}

static xpc_object_t digitizerPoint(CGPoint q) {
  xpc_object_t d = xpc_dictionary_create(NULL, NULL, 0);
  xpc_dictionary_set_double(d, "x", q.x);
  xpc_dictionary_set_double(d, "y", q.y);
  return d;
}

// One finger, or two (x2, y2: a pinch, live). Through the digitizer service
// when the device has it, else as SimulatorKit's own view sends them
// (Indigo; a foldable's inner screen always, as it needs its own target).
- (void)touch:(Pane *)p phase:(NSString *)phase x:(double)x y:(double)y second:(NSDictionary *)m {
  if (p.device && isTV(p.device)) return;  // no touch screen
  NSEventType t = [phase isEqualToString:@"down"] ? NSEventTypeLeftMouseDown : [phase isEqualToString:@"up"] ? NSEventTypeLeftMouseUp : NSEventTypeLeftMouseDragged;
  int turn = [self rotationOf:p];
  CGPoint pt = unturn(CGPointMake(fmin(fmax(x, 0), 1), fmin(fmax(y, 0), 1)), turn);
  CGPoint pt2 = CGPointZero, *second = NULL;
  if (m[@"x2"]) {
    pt2 = unturn(CGPointMake(fmin(fmax([m[@"x2"] doubleValue], 0), 1), fmin(fmax([m[@"y2"] doubleValue], 0), 1)), turn);
    second = &pt2;
  }
  if ([self digitizerFor:p]) {
    xpc_object_t payload = xpc_dictionary_create(NULL, NULL, 0);
    xpc_dictionary_set_value(payload, "pointOne", digitizerPoint(pt));
    if (second) xpc_dictionary_set_value(payload, "pointTwo", digitizerPoint(pt2));
    xpc_dictionary_set_uint64(payload, "eventType", t == NSEventTypeLeftMouseDown ? 0 : t == NSEventTypeLeftMouseUp ? 2 : 1);
    xpc_dictionary_set_uint64(payload, "edge", 0);
    xpc_dictionary_set_uint64(payload, "target", 0);
    [self digitizer:p send:"IndigoDigitizerEvent" payload:payload];
    return;
  }
  if (second) {
    // Indigo's two-finger message is ignored: the fingers' paths are kept
    // and played by the runner once they lift.
    double now = CACurrentMediaTime() * 1000;
    if (t == NSEventTypeLeftMouseDown || !p.fingers) {
      p.fingers = @[ [NSMutableArray array], [NSMutableArray array] ];
      p.fingersStart = now;
    }
    double ms = now - p.fingersStart;
    [p.fingers[0] addObject:@{@"x" : @(fmin(fmax(x, 0), 1)), @"y" : @(fmin(fmax(y, 0), 1)), @"t" : @(ms)}];
    [p.fingers[1] addObject:@{@"x" : @(fmin(fmax([m[@"x2"] doubleValue], 0), 1)), @"y" : @(fmin(fmax([m[@"y2"] doubleValue], 0), 1)), @"t" : @(ms)}];
    if (t == NSEventTypeLeftMouseUp) {
      NSArray *paths = p.fingers;
      p.fingers = nil;
      [self runner:p.udid command:[self gesture:p paths:paths] done:^(NSString *e) {
        if (e) fprintf(stderr, "simulator-host: gesture: %s\n", e.UTF8String);
      }];
    }
    return;
  }
  [self sendHID:p message:indigoMouse(&pt, NULL, p.touchTarget ?: kTouchScreen, t, 0, 1.0, 1.0)];
}

- (void)button:(Pane *)p name:(NSString *)name {
  // keyboard: shows or hides the software keyboard (as DeviceHub's ⌘K).
  NSDictionary *sources = @{@"home" : @0x0, @"lock" : @0x1, @"side" : @0xbb8, @"siri" : @0x400002, @"keyboard" : @0x3f0};
  NSNumber *src = sources[name];
  // An Apple TV has none of these: the iPhone's Home message crashes its
  // backboardd. Its buttons are the remote's (below).
  if (!src || (p.device && isTV(p.device))) return;
  // The digitizer service takes them as consumer-page usages: Home is Menu,
  // Lock and the side button Power, Siri Voice Command.
  NSNumber *usage = @{@"home" : @0x40, @"lock" : @0x30, @"side" : @0x30, @"siri" : @0xCF}[name];
  if (usage && [self digitizerFor:p]) {
    for (NSNumber *state in @[ @1, @2 ]) {
      dispatch_after(dispatch_time(DISPATCH_TIME_NOW, state.intValue == 1 ? 0 : NSEC_PER_SEC / 20), dispatch_get_main_queue(), ^{
        xpc_object_t d = xpc_dictionary_create(NULL, NULL, 0);
        xpc_dictionary_set_uint64(d, "usagePage", 0x0C);  // consumer
        xpc_dictionary_set_uint64(d, "usageCode", usage.unsignedIntValue);
        xpc_dictionary_set_uint64(d, "state", state.unsignedIntValue);
        [self digitizer:p send:"IndigoButtonEvent" payload:d];
      });
    }
    return;
  }
  [self sendHID:p message:indigoButton(src.unsignedIntValue, kDown, kHardware)];
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC / 20), dispatch_get_main_queue(), ^{
    [self sendHID:p message:indigoButton(src.unsignedIntValue, kUp, kHardware)];
  });
}

// An Apple TV's Siri Remote: each button as the remote's own consumer-page
// usage (Select, Play/Pause…, not keyboard keys standing in for them), on
// the target the simulator's keyboard service takes. The caller sends down
// and up, so a held button is a long press.
//
// Back is the exception: from the keyboard service, tvOS takes the remote's
// Menu usage (0x40) as Home, and AC Back (0x224) does nothing, so Back is
// the Escape key, which tvOS makes its Menu press (back one level).
static const uint32_t kRemoteTarget = 0x64, kConsumerPage = 0x0C, kEscape = 41;

- (void)remote:(Pane *)p name:(NSString *)name phase:(NSString *)phase {
  NSDictionary *usages = @{@"select" : @0x41, @"up" : @0x42, @"down" : @0x43, @"left" : @0x44, @"right" : @0x45,
                           @"play_pause" : @0xCD, @"home" : @0x223, @"volume_up" : @0xE9, @"volume_down" : @0xEA,
                           @"mute" : @0xE2, @"siri" : @0xCF};
  if (!p.device || !isTV(p.device)) return;
  uint32_t dir = [phase isEqualToString:@"up"] ? kUp : kDown;
  if ([name isEqualToString:@"menu"]) {
    if (indigoKey) [self sendHID:p message:indigoKey(kEscape, dir)];
    return;
  }
  NSNumber *usage = usages[name];
  if (!usage || !indigoArbitrary) return;
  [self sendHID:p message:indigoArbitrary(kRemoteTarget, kConsumerPage, usage.unsignedIntValue, dir)];
}

static const uint32_t kShift = 225, kCommand = 227, kUsageC = 6, kUsageV = 25;

- (void)key:(Pane *)p usage:(uint32_t)usage shift:(BOOL)shift cmd:(BOOL)cmd {
  if ([self digitizerFor:p]) {
    if (cmd) [self digitizer:p key:kCommand state:1];
    if (shift) [self digitizer:p key:kShift state:1];
    [self digitizer:p key:usage state:1];
    [self digitizer:p key:usage state:2];
    if (shift) [self digitizer:p key:kShift state:2];
    if (cmd) [self digitizer:p key:kCommand state:2];
    return;
  }
  if (cmd) [self sendHID:p message:indigoKey(kCommand, kDown)];
  if (shift) [self sendHID:p message:indigoKey(kShift, kDown)];
  [self sendHID:p message:indigoKey(usage, kDown)];
  [self sendHID:p message:indigoKey(usage, kUp)];
  if (shift) [self sendHID:p message:indigoKey(kShift, kUp)];
  if (cmd) [self sendHID:p message:indigoKey(kCommand, kUp)];
}

- (void)key:(Pane *)p usage:(uint32_t)usage shift:(BOOL)shift {
  [self key:p usage:usage shift:shift cmd:NO];
}

// simctl pbcopy/pbpaste: the device's pasteboard.
static void runSimctl(NSArray *args, NSData *input, void (^done)(NSData *out)) {
  NSTask *t = [NSTask new];
  t.launchPath = @"/usr/bin/xcrun";
  t.arguments = [@[ @"simctl" ] arrayByAddingObjectsFromArray:args];
  NSPipe *in = [NSPipe pipe], *out = [NSPipe pipe];
  t.standardInput = in;
  t.standardOutput = out;
  t.terminationHandler = ^(NSTask *task) {
    NSData *d = [out.fileHandleForReading readDataToEndOfFile];
    dispatch_async(dispatch_get_main_queue(), ^{ done(d); });
  };
  if (![t launchAndReturnError:nil]) {
    done(nil);
    return;
  }
  if (input) [in.fileHandleForWriting writeData:input];
  [in.fileHandleForWriting closeFile];
}

// Puts text on the device's pasteboard and presses ⌘V.
- (void)paste:(Pane *)p text:(NSString *)text {
  runSimctl(@[ @"pbcopy", p.udid ], [text dataUsingEncoding:NSUTF8StringEncoding], ^(NSData *_) {
    [self key:p usage:kUsageV shift:NO cmd:YES];
  });
}

// Presses ⌘C, then reads the device's pasteboard.
- (void)copy:(Pane *)p seq:(id)seq to:(Conn *)c {
  [self key:p usage:kUsageC shift:NO cmd:YES];
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC / 3), dispatch_get_main_queue(), ^{
    runSimctl(@[ @"pbpaste", p.udid ], nil, ^(NSData *out) {
      NSString *s = out ? [[NSString alloc] initWithData:out encoding:NSUTF8StringEncoding] : nil;
      [self send:@{@"t" : @"copyResult", @"seq" : seq, @"text" : s ?: @""} to:c];
    });
  });
}

// HID keyboard usages for typing ASCII on a US layout.
static BOOL usageFor(unichar c, uint32_t *usage, BOOL *shift) {
  static NSString *plain = @"abcdefghijklmnopqrstuvwxyz1234567890\n\e\b\t -=[]\\;'`,./";
  static NSString *shifted = @"ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*()\n\e\b\t _+{}|:\"~<>?";
  static const uint32_t usages[] = {4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29,
                                    30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47, 48, 49, 51, 52, 53, 54, 55, 56};
  NSRange r = [plain rangeOfString:[NSString stringWithCharacters:&c length:1]];
  if (r.location != NSNotFound) {
    *usage = usages[r.location];
    *shift = NO;
    return YES;
  }
  r = [shifted rangeOfString:[NSString stringWithCharacters:&c length:1]];
  if (r.location != NSNotFound) {
    *usage = usages[r.location];
    *shift = YES;
    return YES;
  }
  return NO;
}

- (void)type:(Pane *)p text:(NSString *)text {
  // Keys for ASCII; anything else (accents, emoji) goes in by pasting.
  for (NSUInteger i = 0; i < text.length; i++) {
    uint32_t usage;
    BOOL shift;
    unichar c = [text characterAtIndex:i];
    if (c != '\r' && !usageFor(c, &usage, &shift)) {
      [self paste:p text:text];
      return;
    }
  }
  for (NSUInteger i = 0; i < text.length; i++) {
    uint32_t usage;
    BOOL shift;
    unichar c = [text characterAtIndex:i];
    if (c == '\r') c = '\n';
    if (usageFor(c, &usage, &shift)) [self key:p usage:usage shift:shift];
  }
}

#pragma mark Runner

// The runner's xctestrun, ready to run: made once per process by prepareRunner.
static NSString *gRunnerXCTestRun;
// The runner's answer being handled, while its RunnerDone runs: for the
// commands that answer more than ok or an error (describe's element).
static NSDictionary *gRunnerReply;

// Output of a command (xcode-select -p), trimmed; nil if it fails.
static NSString *commandOutput(NSString *path, NSArray<NSString *> *args) {
  NSTask *t = [NSTask new];
  t.launchPath = path;
  t.arguments = args;
  NSPipe *out = [NSPipe pipe];
  t.standardOutput = out;
  t.standardError = [NSFileHandle fileHandleWithNullDevice];
  if (![t launchAndReturnError:nil]) return nil;
  NSData *d = [out.fileHandleForReading readDataToEndOfFile];
  [t waitUntilExit];
  if (t.terminationStatus != 0) return nil;
  return [[[NSString alloc] initWithData:d encoding:NSUTF8StringEncoding]
      stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
}

// The runner, ready to start: Contents/Resources/runner (build.sh) holds only Hammock's parts (our test bundle,
// in its runner app's PlugIns; the host app; the xctestrun). The runner app itself is Apple's XCTRunner,
// which isn't ours to ship, so it's made here as xcodebuild makes it, from the template in this Mac's own
// Xcode (the one xcodebuild will run with): the app copied, its executable named after the runner app and
// its Info.plist's placeholders filled in. Into a folder of this process's own, so two hosts (prod and β)
// never share one.
static NSString *prepareRunner(NSString **error) {
  if (gRunnerXCTestRun) return gRunnerXCTestRun;
  NSFileManager *fm = NSFileManager.defaultManager;
  NSString *bundled = [NSBundle.mainBundle.resourcePath stringByAppendingPathComponent:@"runner"];
  if (![fm fileExistsAtPath:bundled]) {
    *error = @"rotation and gestures need the simulator runner, which wasn't built (just simulator, with xcodegen installed)";
    return nil;
  }
  NSString *developer = commandOutput(@"/usr/bin/xcode-select", @[ @"-p" ]);
  NSString *template = [developer stringByAppendingPathComponent:
                                      @"Platforms/iPhoneSimulator.platform/Developer/Library/Xcode/Agents/XCTRunner.app"];
  if (!developer || ![fm fileExistsAtPath:[template stringByAppendingPathComponent:@"XCTRunner"]]) {
    *error = [NSString stringWithFormat:@"rotation and gestures need Xcode's XCTest runner, which isn't in %@ (is Xcode selected? xcode-select -p)",
                                        developer ?: @"the selected developer folder"];
    return nil;
  }
  NSString *dir = [NSTemporaryDirectory() stringByAppendingFormat:@"hmk-sim-runner-%d", getpid()];
  [fm removeItemAtPath:dir error:nil];
  NSError *e = nil;
  if (![fm copyItemAtPath:bundled toPath:dir error:&e]) {
    *error = [NSString stringWithFormat:@"couldn't prepare the simulator runner: %@", e.localizedDescription];
    return nil;
  }
  NSString *xctestrun = nil;
  for (NSString *f in [fm contentsOfDirectoryAtPath:dir error:nil]) {
    if ([f.pathExtension isEqualToString:@"xctestrun"]) xctestrun = [dir stringByAppendingPathComponent:f];
  }
  BOOL made = NO;
  for (NSString *rel in [fm subpathsOfDirectoryAtPath:dir error:nil]) {
    // <products>/HammockSimRunner-Runner.plugins (build.sh) becomes HammockSimRunner-Runner.app, named for
    // the test target, as the xctestrun expects.
    if (![rel.lastPathComponent hasSuffix:@"-Runner.plugins"]) continue;
    NSString *plugins = [dir stringByAppendingPathComponent:rel];
    NSString *name = rel.lastPathComponent.stringByDeletingPathExtension;
    NSString *app = [[plugins stringByDeletingLastPathComponent] stringByAppendingPathComponent:[name stringByAppendingPathExtension:@"app"]];
    NSMutableDictionary *info = [NSMutableDictionary dictionaryWithContentsOfFile:[template stringByAppendingPathComponent:@"Info.plist"]];
    if (!info) break;
    info[@"CFBundleExecutable"] = name;
    info[@"CFBundleName"] = name;
    info[@"CFBundleIdentifier"] = @"com.homegrownsw.hammock.simrunner.xctrunner";
    made = [fm createDirectoryAtPath:app withIntermediateDirectories:NO attributes:nil error:&e] &&
           [fm moveItemAtPath:plugins toPath:[app stringByAppendingPathComponent:@"PlugIns"] error:&e] &&
           [fm copyItemAtPath:[template stringByAppendingPathComponent:@"XCTRunner"] toPath:[app stringByAppendingPathComponent:name] error:&e] &&
           [info writeToURL:[NSURL fileURLWithPath:[app stringByAppendingPathComponent:@"Info.plist"]] error:&e];
    [fm copyItemAtPath:[template stringByAppendingPathComponent:@"PkgInfo"] toPath:[app stringByAppendingPathComponent:@"PkgInfo"] error:nil];
    break;
  }
  if (!xctestrun || !made) {
    [fm removeItemAtPath:dir error:nil];
    *error = [NSString stringWithFormat:@"couldn't prepare the simulator runner from %@%@", template,
                                        e ? [@": " stringByAppendingString:e.localizedDescription] : @""];
    return nil;
  }
  gRunnerXCTestRun = xctestrun;
  return xctestrun;
}

// Sends one command to the device's runner, starting it if need be (the
// first start takes a while: xcodebuild installs and launches it).
// The runner's gesture command for fingers' paths as they show (x, y 0–1, t
// ms), mapped onto the screen's own portrait (its framebuffer), however the
// device is turned.
- (NSDictionary *)gesture:(Pane *)p paths:(NSArray *)in {
  int turn = [self rotationOf:p];
  NSMutableArray *paths = [NSMutableArray array];
  for (NSArray *path in [in isKindOfClass:NSArray.class] ? in : @[]) {
    NSMutableArray *out = [NSMutableArray array];
    for (NSDictionary *s in [path isKindOfClass:NSArray.class] ? path : @[]) {
      CGPoint q = unturn(CGPointMake([s[@"x"] doubleValue], [s[@"y"] doubleValue]), turn);
      [out addObject:@{@"x" : @(q.x), @"y" : @(q.y), @"t" : s[@"t"] ?: @0}];
    }
    [paths addObject:out];
  }
  NSMutableDictionary *g = [@{@"cmd" : @"gesture", @"paths" : paths} mutableCopy];
  // A foldable's inner screen is a display of its own: XCTest numbers it
  // by its screenID (the cover is the main display, 0), and takes points
  // in its framebuffer, which isn't the size of the main screen.
  IOSurfaceRef surface = surfaceOf(p);
  if (p.inner && p.screenID && surface) {
    double k = p.scale ?: 1;
    g[@"display"] = @(p.screenID);
    g[@"w"] = @(IOSurfaceGetWidth(surface) / k);
    g[@"h"] = @(IOSurfaceGetHeight(surface) / k);
  }
  return g;
}

- (void)runner:(NSString *)udid command:(NSDictionary *)cmd done:(RunnerDone)done {
  Runner *r = self.runners[udid];
  if (!r) {
    NSString *error = nil;
    r = [self startRunner:udid error:&error];
    if (!r) {
      done(error);
      return;
    }
  }
  NSMutableData *line = [[NSJSONSerialization dataWithJSONObject:cmd options:0 error:nil] mutableCopy];
  [line appendBytes:"\n" length:1];
  [r.waiting addObject:[done copy]];
  if (r.ready) (void)write(r.fd, line.bytes, line.length);
  else [r.queued addObject:line];
}

- (Runner *)startRunner:(NSString *)udid error:(NSString **)error {
  NSString *xctestrun = prepareRunner(error);
  if (!xctestrun) return nil;
  Runner *r = [Runner new];
  r.udid = udid;
  r.fd = -1;
  r.buf = [NSMutableData data];
  r.queued = [NSMutableArray array];
  r.waiting = [NSMutableArray array];
  // Short: a Unix socket path has 104 bytes at most.
  r.socketPath = [NSTemporaryDirectory() stringByAppendingFormat:@"hmk-sim-%@.sock", [udid substringToIndex:MIN(8, udid.length)]];
  unlink(r.socketPath.fileSystemRepresentation);
  r.listenFd = socket(AF_UNIX, SOCK_STREAM, 0);
  struct sockaddr_un addr = {.sun_family = AF_UNIX};
  strlcpy(addr.sun_path, r.socketPath.fileSystemRepresentation, sizeof(addr.sun_path));
  if (bind(r.listenFd, (struct sockaddr *)&addr, sizeof(addr)) != 0 || listen(r.listenFd, 1) != 0) {
    *error = [NSString stringWithFormat:@"simulator runner socket: %s", strerror(errno)];
    close(r.listenFd);
    return nil;
  }
  self.runners[udid] = r;
  r.acceptSrc = dispatch_source_create(DISPATCH_SOURCE_TYPE_READ, r.listenFd, 0, dispatch_get_main_queue());
  __weak Runner *wr = r;
  dispatch_source_set_event_handler(r.acceptSrc, ^{ [gHost runnerConnected:wr]; });
  dispatch_resume(r.acceptSrc);

  // xcodebuild's logs and result bundle, which would otherwise go in a new folder in
  // ~/Library/Developer/Xcode/DerivedData each time (the xctestrun's path has this process's id in it), never
  // removed. Nothing is built: it's only this run's, beside the runner, emptied each time.
  NSString *derived = [xctestrun.stringByDeletingLastPathComponent stringByAppendingFormat:@"/derived-%@", udid];
  [NSFileManager.defaultManager removeItemAtPath:derived error:nil];
  NSTask *t = [NSTask new];
  t.launchPath = @"/usr/bin/xcrun";
  t.arguments = @[ @"xcodebuild", @"test-without-building", @"-xctestrun", xctestrun, @"-destination", [@"id=" stringByAppendingString:udid],
                   @"-only-testing", @"HammockSimRunner/HammockSimRunner/testServe", @"-test-timeouts-enabled", @"NO",
                   @"-collect-test-diagnostics", @"never", @"-parallel-testing-enabled", @"NO", @"-derivedDataPath", derived ];
  NSMutableDictionary *env = [NSProcessInfo.processInfo.environment mutableCopy];
  env[@"TEST_RUNNER_HMK_SIM_RUNNER_SOCKET"] = r.socketPath;
  t.environment = env;
  NSString *log = [NSTemporaryDirectory() stringByAppendingFormat:@"hmk-sim-runner-%@.log", udid];
  [NSFileManager.defaultManager createFileAtPath:log contents:nil attributes:nil];
  NSFileHandle *lh = [NSFileHandle fileHandleForWritingAtPath:log];
  t.standardOutput = lh;
  t.standardError = lh;
  t.terminationHandler = ^(NSTask *task) {
    dispatch_async(dispatch_get_main_queue(), ^{
      Runner *r = wr;
      if (r) [gHost stopRunner:r error:[NSString stringWithFormat:@"the simulator runner stopped (xcodebuild exited %d; see %@)", task.terminationStatus, log]];
    });
  };
  NSError *e = nil;
  if (![t launchAndReturnError:&e]) {
    [self stopRunner:r error:nil];
    *error = [NSString stringWithFormat:@"couldn't start xcodebuild: %@", e.localizedDescription];
    return nil;
  }
  r.task = t;
  fprintf(stderr, "simulator-host: starting the runner for %s (log %s)\n", udid.UTF8String, log.UTF8String);
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 180 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
    Runner *r = wr;
    if (r && !r.ready) [gHost stopRunner:r error:@"the simulator runner didn't start in time"];
  });
  return r;
}

- (void)runnerConnected:(Runner *)r {
  if (!r || r.fd >= 0) return;
  int fd = accept(r.listenFd, NULL, NULL);
  if (fd < 0) return;
  r.fd = fd;
  dispatch_source_cancel(r.acceptSrc);
  r.readSrc = dispatch_source_create(DISPATCH_SOURCE_TYPE_READ, fd, 0, dispatch_get_main_queue());
  __weak Runner *wr = r;
  dispatch_source_set_event_handler(r.readSrc, ^{
    Runner *r = wr;
    if (!r) return;
    char b[16384];
    ssize_t n = read(r.fd, b, sizeof b);
    if (n <= 0) {
      [gHost stopRunner:r error:@"the simulator runner disconnected"];
      return;
    }
    [r.buf appendBytes:b length:n];
    for (;;) {
      NSRange nl = [r.buf rangeOfData:[NSData dataWithBytes:"\n" length:1] options:0 range:NSMakeRange(0, r.buf.length)];
      if (nl.location == NSNotFound) break;
      NSData *line = [r.buf subdataWithRange:NSMakeRange(0, nl.location)];
      [r.buf replaceBytesInRange:NSMakeRange(0, nl.location + 1) withBytes:NULL length:0];
      [gHost runner:r said:[NSJSONSerialization JSONObjectWithData:line options:0 error:nil]];
    }
  });
  dispatch_resume(r.readSrc);
}

- (void)runner:(Runner *)r said:(NSDictionary *)m {
  if (![m isKindOfClass:NSDictionary.class]) return;
  if (m[@"device"]) [self refreshSoon:r.udid];  // it may have turned
  if ([m[@"ready"] boolValue]) {
    r.ready = YES;
    fprintf(stderr, "simulator-host: runner ready for %s\n", r.udid.UTF8String);
    for (NSData *line in r.queued) (void)write(r.fd, line.bytes, line.length);
    [r.queued removeAllObjects];
    return;
  }
  if (r.waiting.count == 0) return;
  RunnerDone done = r.waiting.firstObject;
  [r.waiting removeObjectAtIndex:0];
  gRunnerReply = m;
  done([m[@"ok"] boolValue] ? nil : (m[@"error"] ?: @"the runner failed"));
  gRunnerReply = nil;
}

// Ends the runner: closing its socket ends its test, and xcodebuild with it.
- (void)stopRunner:(Runner *)r error:(NSString *)error {
  if (!r || r.stopping) return;
  r.stopping = YES;
  if (self.runners[r.udid] == r) [self.runners removeObjectForKey:r.udid];
  if (r.acceptSrc && !dispatch_source_testcancel(r.acceptSrc)) dispatch_source_cancel(r.acceptSrc);
  if (r.readSrc) dispatch_source_cancel(r.readSrc);
  if (r.fd >= 0) close(r.fd);
  close(r.listenFd);
  unlink(r.socketPath.fileSystemRepresentation);
  NSTask *t = r.task;
  if (t.running) {
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
      if (t.running) [t terminate];
    });
  }
  NSArray *waiting = [r.waiting copy];
  [r.waiting removeAllObjects];
  for (RunnerDone done in waiting) done(error ?: @"the simulator runner stopped");
}

#pragma mark Guest helper (foldables)

// Sends a line to the device's guest helper, starting it if need be.
- (void)guest:(NSString *)udid command:(NSString *)line done:(RunnerDone)done {
  Guest *g = self.guests[udid];
  if (!g) {
    NSString *path = [NSBundle.mainBundle.resourcePath stringByAppendingPathComponent:@"hmk-sim-guest"];
    if (![NSFileManager.defaultManager isExecutableFileAtPath:path]) {
      done(@"the simulator guest helper wasn't built (just simulator)");
      return;
    }
    g = [Guest new];
    g.udid = udid;
    g.buf = [NSMutableData data];
    g.queued = [NSMutableArray array];
    g.waiting = [NSMutableArray array];
    NSTask *t = [NSTask new];
    t.launchPath = @"/usr/bin/xcrun";
    t.arguments = @[ @"simctl", @"spawn", udid, path ];
    NSPipe *in = [NSPipe pipe], *out = [NSPipe pipe];
    t.standardInput = in;
    t.standardOutput = out;
    t.standardError = [NSFileHandle fileHandleWithNullDevice];
    __weak Guest *wg = g;
    out.fileHandleForReading.readabilityHandler = ^(NSFileHandle *h) {
      NSData *d = h.availableData;
      dispatch_async(dispatch_get_main_queue(), ^{
        Guest *g = wg;
        if (!g) return;
        if (d.length == 0) {
          h.readabilityHandler = nil;
          [gHost stopGuest:g error:@"the simulator guest helper stopped"];
          return;
        }
        [g.buf appendData:d];
        for (;;) {
          NSRange nl = [g.buf rangeOfData:[NSData dataWithBytes:"\n" length:1] options:0 range:NSMakeRange(0, g.buf.length)];
          if (nl.location == NSNotFound) break;
          NSString *reply = [[NSString alloc] initWithData:[g.buf subdataWithRange:NSMakeRange(0, nl.location)] encoding:NSUTF8StringEncoding];
          [g.buf replaceBytesInRange:NSMakeRange(0, nl.location + 1) withBytes:NULL length:0];
          [gHost guest:g said:reply ?: @""];
        }
      });
    };
    t.terminationHandler = ^(NSTask *_) {
      dispatch_async(dispatch_get_main_queue(), ^{ if (wg) [gHost stopGuest:wg error:@"the simulator guest helper stopped"]; });
    };
    NSError *e = nil;
    if (![t launchAndReturnError:&e]) {
      done([NSString stringWithFormat:@"couldn't start the guest helper: %@", e.localizedDescription]);
      return;
    }
    g.task = t;
    g.in = in.fileHandleForWriting;
    self.guests[udid] = g;
  }
  [g.waiting addObject:[done copy]];
  if (g.ready) [g.in writeData:[[line stringByAppendingString:@"\n"] dataUsingEncoding:NSUTF8StringEncoding]];
  else [g.queued addObject:line];
}

- (void)guest:(Guest *)g said:(NSString *)reply {
  if (!g.ready) {
    if ([reply isEqualToString:@"READY"]) {
      g.ready = YES;
      for (NSString *line in g.queued) [g.in writeData:[[line stringByAppendingString:@"\n"] dataUsingEncoding:NSUTF8StringEncoding]];
      [g.queued removeAllObjects];
    } else {
      [self stopGuest:g error:reply.length ? reply : @"the simulator guest helper failed"];
    }
    return;
  }
  if (g.waiting.count == 0) return;
  RunnerDone done = g.waiting.firstObject;
  [g.waiting removeObjectAtIndex:0];
  done([reply isEqualToString:@"OK"] ? nil : [reply stringByReplacingOccurrencesOfString:@"ERROR " withString:@""]);
}

- (void)stopGuest:(Guest *)g error:(NSString *)error {
  if (!g) return;
  if (self.guests[g.udid] == g) [self.guests removeObjectForKey:g.udid];
  @try {
    [g.in closeFile];  // its stdin ends: it exits
  } @catch (NSException *e) {
  }
  NSArray *waiting = [g.waiting copy];
  [g.waiting removeAllObjects];
  [g.queued removeAllObjects];
  for (RunnerDone done in waiting) done(error);
}

// The fold: hinge to degrees (0 closed, 180 flat) over ms, then the lit
// screen is shown.
- (void)hinge:(Pane *)p angle:(double)angle ms:(double)ms done:(RunnerDone)done {
  NSString *udid = p.udid;
  [self guest:udid command:[NSString stringWithFormat:@"hinge %g %g", angle, ms] done:^(NSString *error) {
    if (!error) {
      gHost.hinges[udid] = @(angle);
      for (Pane *q in gHost.panes.allValues) {
        if ([q.udid isEqualToString:udid]) [gHost broadcast:[gHost stateOf:q]];
      }
    }
    // The device swaps screens as it settles.
    static const double settle[] = {0.3, 0.8, 1.5, 3};
    for (int i = 0; i < 4; i++) {
      dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(settle[i] * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{ [gHost recheckScreens:udid]; });
    }
    done(error);
  }];
}

// A foldable turns through its motion relay (the guest helper), which is
// quicker than the XCTest runner and works open or closed.
- (void)rotateFoldable:(Pane *)p value:(NSString *)value done:(RunnerDone)done {
  NSArray *clockwise = @[ @"portrait", @"landscape-right", @"upside-down", @"landscape-left" ];
  NSDictionary *turns = @{@"portrait" : @0, @"landscape-right" : @90, @"upside-down" : @180, @"landscape-left" : @270};
  NSString *udid = p.udid;
  int now = [self.rotations[udid] intValue];
  NSString *to = value;
  if ([value isEqualToString:@"left"] || [value isEqualToString:@"right"]) {
    to = clockwise[(now / 90 + ([value isEqualToString:@"right"] ? 1 : 3)) % 4];
  }
  if (!turns[to]) {
    done(@"orientation: portrait, upside-down, landscape-left, landscape-right, left or right");
    return;
  }
  [self guest:udid command:[@"orientation " stringByAppendingString:to] done:^(NSString *error) {
    if (!error) {
      gHost.rotations[udid] = turns[to];
      [gHost refreshSoon:udid];
    }
    done(error);
  }];
}

#pragma mark Screenshots

- (void)shot:(Pane *)p pixels:(BOOL)pixels seq:(id)seq to:(Conn *)c {
  IOSurfaceRef s = surfaceOf(p);
  if (!s) {
    [self send:@{@"t" : @"shotResult", @"seq" : seq, @"error" : @"the simulator isn't showing anything yet"} to:c];
    return;
  }
  CIImage *img = [CIImage imageWithIOSurface:s];
  // In points: what an agent reads doesn't need the Retina pixels. A
  // screenshot someone saves keeps them.
  if (!pixels) {
    double k = 1 / (p.scale ?: 1);
    img = [img imageByApplyingTransform:CGAffineTransformMakeScale(k, k)];
  }
  if (p.turn) {
    // As it's showing (CIImage's y runs up, so clockwise is negative).
    img = [img imageByApplyingTransform:CGAffineTransformMakeRotation(-p.turn * M_PI / 180)];
    img = [img imageByApplyingTransform:CGAffineTransformMakeTranslation(-img.extent.origin.x, -img.extent.origin.y)];
  }
  NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCIImage:img];
  NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
  [self send:@{@"t" : @"shotResult", @"seq" : seq, @"png" : [png base64EncodedStringWithOptions:0], @"w" : @(rep.pixelsWide), @"h" : @(rep.pixelsHigh)} to:c];
}

- (NSArray *)deviceList {
  NSMutableArray *out = [NSMutableArray array];
  for (id d in allDevices()) {
    if (![[d valueForKey:@"available"] boolValue]) continue;
    id rt = [d valueForKey:@"runtime"];
    [out addObject:@{@"udid" : [[d valueForKey:@"UDID"] UUIDString], @"name" : [d valueForKey:@"name"] ?: @"",
                     @"runtime" : [rt valueForKey:@"name"] ?: @"", @"booted" : @(booted(d)), @"platform" : isTV(d) ? @"tvOS" : @"iOS"}];
  }
  return out;
}

#pragma mark Video

- (Session *)session:(NSString *)sid {
  for (Pane *p in self.panes.allValues) {
    for (Session *s in p.sessions) {
      if ([s.sid isEqualToString:sid]) return s;
    }
  }
  return nil;
}

- (void)stopSession:(Session *)s {
  [s.encoder invalidate];
  [s.pane.sessions removeObject:s];
}

// A new frame on the device: encode it for this viewer, at most fps times a
// second; one that comes too soon is encoded when its turn comes, so the
// last frame of a burst is never lost.
- (void)frameFor:(Session *)s {
  s.dirty = YES;
  if (s.scheduled || s.held) return;
  CFTimeInterval interval = 1.0 / (s.encoder.fps ?: 60), wait = s.last + interval - CACurrentMediaTime();
  if (wait <= 0) {
    [self encode:s];
    return;
  }
  s.scheduled = YES;
  __weak Session *ws = s;
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(wait * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
    Session *s = ws;
    if (!s) return;
    s.scheduled = NO;
    if (s.dirty && !s.held) [self encode:s];
  });
}

- (void)encode:(Session *)s {
  Pane *p = s.pane;
  IOSurfaceRef surf = surfaceOf(p);
  if (!surf) return;
  s.dirty = NO;
  s.last = CACurrentMediaTime();
  [s.encoder encodeSurface:surf];
}

- (void)sendFrame:(NSData *)avcc info:(HammockFrameInfo)info session:(Session *)s {
  Conn *c = s.conn;
  if (!c || ![self.conns containsObject:c]) return;
  BOOL lost = s.lost;
  BOOL admit = HammockAdmitFrame(&lost, info.keyframe, c.out.length, s.encoder);
  s.lost = lost;
  if (!admit) return;
  [c.out appendData:HammockMediaRecord(s.sid, avcc, info)];
  if (c.out.length > 64 << 20) {
    [self drop:c];
    return;
  }
  [self flush:c];
}

- (void)handleMedia:(NSDictionary *)m from:(Conn *)c {
  NSString *t = m[@"t"], *sid = m[@"sid"] ?: @"";
  if ([t isEqualToString:@"encode"]) {
    Pane *p = self.panes[m[@"id"] ?: @""];
    if (!p) return;
    Session *old = [self session:sid];
    if (old) [self stopSession:old];
    Session *s = [Session new];
    s.sid = sid;
    s.pane = p;
    s.conn = c;
    __weak Session *ws = s;
    s.encoder = [[HammockEncoder alloc] initWithBitrate:[m[@"bitrate"] intValue] ?: 4000000 fps:[m[@"fps"] intValue] ?: 60
                                           maxPixels:[m[@"maxPixels"] intValue]
                                              output:^(NSData *avcc, HammockFrameInfo info) {
      if (ws) [gHost sendFrame:avcc info:info session:ws];
    }];
    s.encoder.rotation = p.turn;
    if (!p.sessions) p.sessions = [NSMutableArray array];
    [p.sessions addObject:s];
    [self encode:s];  // the first frame (a keyframe) straight away
    return;
  }
  Session *s = [self session:sid];
  if (!s) return;
  if ([t isEqualToString:@"rate"]) {
    if (m[@"bitrate"]) s.encoder.bitrate = [m[@"bitrate"] intValue];
    if (m[@"fps"]) s.encoder.fps = [m[@"fps"] intValue];
  } else if ([t isEqualToString:@"keyframe"]) {
    // Encoded now even if the screen is still: the viewer has nothing.
    [s.encoder requestKeyframe];
    if (!s.held) [self encode:s];
    else s.dirty = YES;
  } else if ([t isEqualToString:@"refresh"]) {
    // After a loss: a frame from an LTR the viewer has (or a keyframe).
    [s.encoder requestRefresh];
    if (!s.held) [self encode:s];
    else s.dirty = YES;
  } else if ([t isEqualToString:@"ltr"]) {
    [s.encoder acknowledgeLTR:m[@"tokens"]];
  } else if ([t isEqualToString:@"hold"]) {
    s.held = [m[@"on"] boolValue];
    if (!s.held && s.dirty) [self frameFor:s];
  } else if ([t isEqualToString:@"stop"]) {
    [self stopSession:s];
  }
}

#pragma mark Messages

- (void)handle:(NSDictionary *)m from:(Conn *)c {
  NSString *t = m[@"t"];
  if ([t isEqualToString:@"quit"]) exit(0);
  if ([t isEqualToString:@"media"]) {
    [self send:@{@"t" : @"mediaReady"} to:c];
    c.media = YES;
    return;
  }
  if (c.media) {
    [self handleMedia:m from:c];
    return;
  }
  // Answered once everything sent before it on this connection is done
  // (lines are handled in order): a close's teardown, before the daemon
  // shuts the device down.
  if ([t isEqualToString:@"barrier"]) {
    [self send:@{@"t" : @"barrierResult", @"seq" : m[@"seq"] ?: @0} to:c];
    return;
  }
  if ([t isEqualToString:@"devices"]) {
    [self send:@{@"t" : @"devicesResult", @"seq" : m[@"seq"] ?: @0, @"devices" : [self deviceList]} to:c];
    return;
  }
  NSString *pid = m[@"id"] ?: @"";
  if ([t isEqualToString:@"open"]) {
    [self open:pid udid:m[@"udid"] ?: @""];
    return;
  }
  if ([t isEqualToString:@"emuOpen"]) {
    [self emuOpen:m];
    return;
  }
  if ([t isEqualToString:@"emuFrame"]) {
    Pane *ep = self.panes[pid];
    if (ep) [self emuFrame:ep w:[m[@"w"] intValue] h:[m[@"h"] intValue]];
    return;
  }
  if ([t isEqualToString:@"jpegFrame"]) {
    Pane *ep = self.panes[pid];
    if (ep) [self jpegFrame:ep path:m[@"path"] ?: @""];
    return;
  }
  Pane *p = self.panes[pid];
  if ([t isEqualToString:@"shot"]) {
    if (p) [self shot:p pixels:[m[@"pixels"] boolValue] seq:m[@"seq"] ?: @0 to:c];
    else [self send:@{@"t" : @"shotResult", @"seq" : m[@"seq"] ?: @0, @"error" : @"no such simulator pane"} to:c];
    return;
  }
  if ([t isEqualToString:@"copy"]) {
    if (p) [self copy:p seq:m[@"seq"] ?: @0 to:c];
    else [self send:@{@"t" : @"copyResult", @"seq" : m[@"seq"] ?: @0, @"text" : @""} to:c];
    return;
  }
  if ([t isEqualToString:@"describe"]) {
    // What's at a point, for a design note's pin (pins.go): the frontmost
    // app's accessibility element there, from the runner. x and y are of the
    // screen as it shows, which is how the app's frame is turned too.
    id seq = m[@"seq"] ?: @0;
    __weak Conn *wc = c;
    RunnerDone reply = ^(NSString *error) {
      Conn *c = wc;
      if (!c) return;
      NSMutableDictionary *r = [@{@"t" : @"runnerResult", @"seq" : seq} mutableCopy];
      if (error) r[@"error"] = error;
      else r[@"element"] = gRunnerReply[@"element"] ?: NSNull.null;
      [gHost send:r to:c];
    };
    if (!p) reply(@"no such simulator pane");
    else if (p.device && isTV(p.device)) reply(@"an Apple TV's screen can't be looked into");
    else [self runner:p.udid command:@{@"cmd" : @"describe", @"x" : m[@"x"] ?: @0, @"y" : m[@"y"] ?: @0} done:reply];
    return;
  }
  if ([t isEqualToString:@"rotate"] || [t isEqualToString:@"gesture"] || [t isEqualToString:@"hinge"]) {
    id seq = m[@"seq"] ?: @0;
    if (!p) {
      [self send:@{@"t" : @"runnerResult", @"seq" : seq, @"error" : @"no such simulator pane"} to:c];
      return;
    }
    __weak Conn *wc = c;
    RunnerDone reply = ^(NSString *error) {
      Conn *c = wc;
      if (!c) return;
      NSMutableDictionary *r = [@{@"t" : @"runnerResult", @"seq" : seq} mutableCopy];
      if (error) r[@"error"] = error;
      [gHost send:r to:c];
    };
    if (p.device && isTV(p.device)) {
      reply(@"an Apple TV doesn't rotate or take touches: use its remote");
      return;
    }
    if ([t isEqualToString:@"hinge"]) {
      if (!p.foldable) reply(@"this simulator doesn't fold");
      else [self hinge:p angle:fmin(fmax([m[@"angle"] doubleValue], 0), 180) ms:[m[@"ms"] doubleValue] done:reply];
      return;
    }
    if ([t isEqualToString:@"rotate"] && p.foldable) {
      [self rotateFoldable:p value:m[@"value"] ?: @"" done:reply];
      return;
    }
    NSDictionary *cmd = @{@"cmd" : @"orientation", @"value" : m[@"value"] ?: @""};
    if ([t isEqualToString:@"gesture"]) cmd = [self gesture:p paths:m[@"paths"]];
    [self runner:p.udid command:cmd done:reply];
    return;
  }
  if (!p) return;
  if ([t isEqualToString:@"close"]) {
    [self teardown:p];
  } else if ([t isEqualToString:@"attach"]) {
    p.viewer = c;
    [self sendLayer:p];
    [self send:[self stateOf:p] to:c];
  } else if ([t isEqualToString:@"detach"]) {
    if (p.viewer == c) p.viewer = nil;
  } else if ([t isEqualToString:@"touch"]) {
    [self touch:p phase:m[@"phase"] x:[m[@"x"] doubleValue] y:[m[@"y"] doubleValue] second:m];
  } else if ([t isEqualToString:@"button"]) {
    [self button:p name:m[@"name"]];
  } else if ([t isEqualToString:@"remote"]) {
    [self remote:p name:m[@"name"] ?: @"" phase:m[@"phase"] ?: @"down"];
  } else if ([t isEqualToString:@"text"]) {
    [self type:p text:m[@"text"] ?: @""];
  } else if ([t isEqualToString:@"key"]) {
    [self key:p usage:[m[@"usage"] unsignedIntValue] shift:[m[@"shift"] boolValue] cmd:[m[@"cmd"] boolValue]];
  } else if ([t isEqualToString:@"paste"]) {
    [self paste:p text:m[@"text"] ?: @""];
  }
}

@end

@implementation CaptureSink
- (void)captureOutput:(AVCaptureOutput *)output didOutputSampleBuffer:(CMSampleBufferRef)sb fromConnection:(AVCaptureConnection *)c {
  CVPixelBufferRef pb = CMSampleBufferGetImageBuffer(sb);
  if (!pb || !CVPixelBufferGetIOSurface(pb)) return;
  CVPixelBufferRetain(pb);
  dispatch_async(dispatch_get_main_queue(), ^{
    Pane *p = self.pane;
    if (p && p.captureSink == self) [gHost showFrame:p surface:CVPixelBufferGetIOSurface(pb) buffer:pb];
    CVPixelBufferRelease(pb);
  });
}
@end

int main(int argc, char **argv) {
  @autoreleasepool {
    NSString *socketPath = nil;
    for (int i = 1; i < argc; i++) {
      if (!strncmp(argv[i], "--socket=", 9)) socketPath = @(argv[i] + 9);
    }
    if (!socketPath) {
      fprintf(stderr, "usage: Hammock Simulator --socket=PATH\n");
      return 2;
    }
    // Only Apple's own frameworks are loaded (library validation is off).
    NSString *cs = @"/Library/Developer/PrivateFrameworks/CoreSimulator.framework";
    if (!signedByApple(cs) || !dlopen([cs stringByAppendingPathComponent:@"CoreSimulator"].fileSystemRepresentation, RTLD_NOW)) {
      fprintf(stderr, "simulator-host: CoreSimulator not found, or not signed by Apple (install Xcode)\n");
      return 1;
    }
    NSString *skDir = [developerDir() stringByAppendingPathComponent:@"../SharedFrameworks/SimulatorKit.framework"];
    void *sk = NULL;
    if (signedByApple(skDir)) {
      sk = dlopen([skDir stringByAppendingPathComponent:@"SimulatorKit"].fileSystemRepresentation, RTLD_NOW);
    } else {
      fprintf(stderr, "simulator-host: SimulatorKit at %s isn't signed by Apple; not loading it\n", skDir.fileSystemRepresentation);
    }
    indigoMouse = (MouseFn)(sk ? dlsym(sk, "IndigoHIDMessageForMouseNSEvent") : NULL);
    indigoButton = (ButtonFn)(sk ? dlsym(sk, "IndigoHIDMessageForButton") : NULL);
    indigoKey = (KeyFn)(sk ? dlsym(sk, "IndigoHIDMessageForKeyboardArbitrary") : NULL);
    indigoArbitrary = (ArbitraryFn)(sk ? dlsym(sk, "IndigoHIDMessageForHIDArbitrary") : NULL);
    if (!indigoMouse || !indigoButton || !indigoKey || !indigoArbitrary) fprintf(stderr, "simulator-host: SimulatorKit input unavailable: %s\n", dlerror());

    NSApplication *app = NSApplication.sharedApplication;
    app.activationPolicy = NSApplicationActivationPolicyProhibited;
    gHost = [Host new];
    gHost.socketPath = socketPath;
    gHost.panes = [NSMutableDictionary dictionary];
    gHost.runners = [NSMutableDictionary dictionary];
    gHost.rotations = [NSMutableDictionary dictionary];
    gHost.hinges = [NSMutableDictionary dictionary];
    gHost.guests = [NSMutableDictionary dictionary];
    gHost.conns = [NSMutableArray array];
    struct stat st;
    gHost.built = stat(argv[0], &st) == 0 ? st.st_mtime : 0;
    [gHost listen];
    [app run];
  }
  return 0;
}
