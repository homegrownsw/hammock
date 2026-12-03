// The simulator runner's one "test": it connects to the host's Unix socket
// (HMK_SIM_RUNNER_SOCKET, passed as TEST_RUNNER_HMK_SIM_RUNNER_SOCKET to
// xcodebuild) and serves commands until the host closes it. One JSON object
// per line each way:
//
//   {"cmd":"orientation","value":"portrait|upside-down|landscape-left|landscape-right|left|right"}
//       left and right: a quarter turn of the device from where it is
//   {"cmd":"gesture","paths":[[{"x":0.4,"y":0.5,"t":0},{"x":0.2,"y":0.5,"t":300}],[…]]}
//       fingers' paths; x and y are 0–1 of the device's native portrait (the
//       framebuffer, however the device is turned), t in ms; on a foldable's
//       inner screen also "display" (its screenID) and "w", "h" (its
//       framebuffer, in points)
//   {"cmd":"describe","x":0.5,"y":0.5}
//       the accessibility element at a point of the screen as it shows (x
//       and y 0–1 of the frontmost app's frame, turned as it is), for a
//       design note's pin: the reply has "element", {app, type, label,
//       identifier, value, title, placeholder, enabled, selected, frame {x,
//       y, w, h}, screen {w, h} (points), path (the types of the elements
//       it's in)}, or null for none
//
// replies {"ok":true,"device":N} or {"ok":false,"error":"…","device":N}, N being
// the device's UIDeviceOrientation after the command.
//
// XCUIDevice's orientation is public API. Gestures use XCTest's private
// XCSynthesizedEventRecord and XCPointerEventPath, which drive any number of
// fingers (the host's Indigo touches carry one).
#import <XCTest/XCTest.h>
#import <objc/message.h>
#import <sys/socket.h>
#import <sys/un.h>
#import <arpa/inet.h>
#import <ifaddrs.h>
#import <netinet/in.h>

static NSString *typeName(XCUIElementType t);

// Whether a connection reached the device over its CoreDevice tunnel: its
// local address is a unique local IPv6 address (fc00::/7) on a utun
// interface, as the tunnel's end on the device is. Wi-Fi, cellular and
// loopback aren't.
static BOOL tunnelOnly(int fd) {
  struct sockaddr_in6 local;
  socklen_t len = sizeof(local);
  if (getsockname(fd, (struct sockaddr *)&local, &len) != 0 || local.sin6_family != AF_INET6) return NO;
  if ((local.sin6_addr.s6_addr[0] & 0xfe) != 0xfc) return NO;
  struct ifaddrs *list = NULL;
  if (getifaddrs(&list) != 0) return NO;
  BOOL ok = NO;
  for (struct ifaddrs *i = list; i && !ok; i = i->ifa_next) {
    if (!i->ifa_addr || i->ifa_addr->sa_family != AF_INET6 || strncmp(i->ifa_name, "utun", 4) != 0) continue;
    ok = memcmp(&((struct sockaddr_in6 *)i->ifa_addr)->sin6_addr, &local.sin6_addr, sizeof(struct in6_addr)) == 0;
  }
  freeifaddrs(list);
  return ok;
}

@interface HammockSimRunner : XCTestCase
@end

// The device's orientation (UIDeviceOrientation), as replies carry it: an
// Apple TV's is always portrait's (1).
static NSInteger deviceOrientation(void) {
#if TARGET_OS_TV
  return 1;
#else
  return XCUIDevice.sharedDevice.orientation;
#endif
}

@implementation HammockSimRunner {
  XCUIApplication *_springboard;
  NSDictionary *_extra;  // the command's answer, besides ok and error (describe's element)
}

- (void)testServe {
  self.continueAfterFailure = YES;
  NSDictionary *env = NSProcessInfo.processInfo.environment;
  _springboard = [[XCUIApplication alloc] initWithBundleIdentifier:@"com.apple.springboard"];
  // A real device: the Mac can't hand it a socket, so it listens (below).
  if ([env[@"HMK_DEVICE_RUNNER_PORT"] length]) {
    [self listenOn:[env[@"HMK_DEVICE_RUNNER_PORT"] intValue] token:env[@"HMK_DEVICE_RUNNER_TOKEN"]];
    return;
  }
  NSString *path = env[@"HMK_SIM_RUNNER_SOCKET"];
  if (!path.length) {
    NSLog(@"hmk-sim-runner: no HMK_SIM_RUNNER_SOCKET");
    return;
  }
  int fd = socket(AF_UNIX, SOCK_STREAM, 0);
  struct sockaddr_un addr = {.sun_family = AF_UNIX};
  strlcpy(addr.sun_path, path.fileSystemRepresentation, sizeof(addr.sun_path));
  if (connect(fd, (struct sockaddr *)&addr, sizeof(addr)) != 0) {
    NSLog(@"hmk-sim-runner: can't connect to %@: %s", path, strerror(errno));
    close(fd);
    return;
  }
  [self serve:fd];
}

// On a real device the runner listens for the Mac (HMK_DEVICE_RUNNER_PORT),
// but only answers connections that came over the device's CoreDevice
// tunnel (tunnelOnly), so nothing on the Wi-Fi or cellular can reach it, and
// a connection must open with the token the Mac made for this run
// (HMK_DEVICE_RUNNER_TOKEN) before anything else is read. The tunnel's
// address changes as it's re-established, so the Mac reads it from
// devicectl each time it connects. One connection at a time; the Mac may
// reconnect. It ends when xcodebuild is stopped.
- (void)listenOn:(int)port token:(NSString *)token {
  if (token.length < 16 || port <= 0) {
    NSLog(@"hmk-sim-runner: a device runner needs HMK_DEVICE_RUNNER_PORT and HMK_DEVICE_RUNNER_TOKEN");
    return;
  }
  int ls = socket(AF_INET6, SOCK_STREAM, 0);
  int one = 1;
  setsockopt(ls, SOL_SOCKET, SO_REUSEADDR, &one, sizeof(one));
  struct sockaddr_in6 a = {.sin6_len = sizeof(a), .sin6_family = AF_INET6, .sin6_port = htons(port), .sin6_addr = in6addr_any};
  if (bind(ls, (struct sockaddr *)&a, sizeof(a)) != 0 || listen(ls, 1) != 0) {
    NSLog(@"hmk-sim-runner: can't listen on port %d: %s", port, strerror(errno));
    close(ls);
    return;
  }
  NSLog(@"hmk-sim-runner: listening on port %d", port);
  for (;;) {
    int fd = accept(ls, NULL, NULL);
    if (fd < 0) {
      if (errno == EINTR) continue;
      break;
    }
    if (!tunnelOnly(fd)) {
      close(fd);
      continue;
    }
    // The token, on a line of its own, within a few seconds.
    struct timeval tv = {.tv_sec = 5};
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    char buf[128];
    size_t n = 0;
    while (n < sizeof(buf) - 1) {
      ssize_t r = read(fd, buf + n, 1);
      if (r <= 0 || buf[n] == '\n') break;
      n++;
    }
    buf[n] = 0;
    BOOL ok = n == strlen(token.UTF8String) && timingsafe_bcmp(buf, token.UTF8String, n) == 0;
    if (!ok) {
      close(fd);
      continue;
    }
    struct timeval none = {0};
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &none, sizeof(none));
    [self serve:fd];
  }
  close(ls);
}

- (void)serve:(int)fd {
  // The screen too, in its own portrait: points, and pixels per point (a
  // real device's Mac has no other way to know them).
#if TARGET_OS_TV
  // An Apple TV's is landscape, and it has no SpringBoard.
  CGSize size = UIScreen.mainScreen.bounds.size;
#else
  CGRect frame = _springboard.frame;
  CGSize size = CGSizeMake(MIN(frame.size.width, frame.size.height), MAX(frame.size.width, frame.size.height));
#endif
  [self send:@{
    @"ready" : @YES,
    @"device" : @(deviceOrientation()),
    @"w" : @(size.width),
    @"h" : @(size.height),
    @"scale" : @(UIScreen.mainScreen.scale)
  }
          to:fd];
  FILE *in = fdopen(dup(fd), "r");
  char *line = NULL;
  size_t cap = 0;
  while (getline(&line, &cap, in) > 0) {
    @autoreleasepool {
      NSData *data = [NSData dataWithBytesNoCopy:line length:strlen(line) freeWhenDone:NO];
      NSDictionary *msg = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
      NSString *error = nil;
      _extra = nil;
      @try {
        error = [msg isKindOfClass:NSDictionary.class] ? [self handle:msg] : @"not JSON";
      } @catch (NSException *e) {
        error = e.reason ?: e.name;
      }
      NSMutableDictionary *reply = [@{@"ok" : @(error == nil)} mutableCopy];
      if (_extra) [reply addEntriesFromDictionary:_extra];
      if (error) reply[@"error"] = error;
      // The device's orientation, for the host to turn its picture by.
      reply[@"device"] = @(deviceOrientation());
      [self send:reply to:fd];
    }
  }
  free(line);
  fclose(in);
  close(fd);
}

- (void)send:(NSDictionary *)reply to:(int)fd {
  NSMutableData *d = [[NSJSONSerialization dataWithJSONObject:reply options:0 error:nil] mutableCopy];
  [d appendBytes:"\n" length:1];
  (void)write(fd, d.bytes, d.length);
}

- (NSString *)handle:(NSDictionary *)msg {
  NSString *cmd = msg[@"cmd"];
#if TARGET_OS_TV
  if ([cmd isEqual:@"remote"]) return [self remote:msg];
#else
  if ([cmd isEqual:@"orientation"]) {
    NSDictionary *names = @{
      @"portrait" : @(UIDeviceOrientationPortrait),
      @"upside-down" : @(UIDeviceOrientationPortraitUpsideDown),
      @"landscape-left" : @(UIDeviceOrientationLandscapeLeft),
      @"landscape-right" : @(UIDeviceOrientationLandscapeRight),
    };
    // left and right turn the device a quarter turn from where it is.
    NSArray *clockwise = @[ @(UIDeviceOrientationPortrait), @(UIDeviceOrientationLandscapeRight),
                            @(UIDeviceOrientationPortraitUpsideDown), @(UIDeviceOrientationLandscapeLeft) ];
    NSNumber *o = names[msg[@"value"]];
    if (!o && ([msg[@"value"] isEqual:@"left"] || [msg[@"value"] isEqual:@"right"])) {
      NSUInteger i = [clockwise indexOfObject:@(deviceOrientation())];
      if (i == NSNotFound) i = 0;  // face up or down: from portrait
      o = clockwise[(i + ([msg[@"value"] isEqual:@"right"] ? 1 : 3)) % 4];
    }
    if (!o) return @"orientation: portrait, upside-down, landscape-left, landscape-right, left or right";
    XCUIDevice.sharedDevice.orientation = o.integerValue;
    return nil;
  }
#endif
  if ([cmd isEqual:@"gesture"]) return [self gesture:msg];
  if ([cmd isEqual:@"describe"]) return [self describe:msg];
  if ([cmd isEqual:@"button"]) return [self button:msg[@"name"]];
  if ([cmd isEqual:@"type"]) return [self typeText:msg[@"text"]];
  if ([cmd isEqual:@"screenshot"]) return [self screenshot:msg];
  if ([cmd isEqual:@"tree"]) return [self tree:msg[@"bundle"]];
  if ([cmd isEqual:@"where"]) return [self where];
  return [NSString stringWithFormat:@"unknown command %@", cmd];
}

// What's showing, for the Mac to settle the screen after the runner
// starts: this app's own state, whether SpringBoard is in front, and the
// identifiers near the top of SpringBoard's tree. One snapshot: querying
// elements one by one waits a second on each that's gone.
- (NSString *)where {
  XCUIApplication *me = [[XCUIApplication alloc] initWithBundleIdentifier:NSBundle.mainBundle.bundleIdentifier ?: @""];
  NSMutableArray *ids = [NSMutableArray array];
#if !TARGET_OS_TV
  id<XCUIElementSnapshot> root = [_springboard snapshotWithError:nil];
  NSMutableArray *level = root ? [NSMutableArray arrayWithObject:root] : [NSMutableArray array];
  for (int depth = 0; depth < 4 && level.count && ids.count < 60; depth++) {
    NSMutableArray *next = [NSMutableArray array];
    for (id<XCUIElementSnapshot> e in level) {
      if (e.identifier.length && ids.count < 60) [ids addObject:e.identifier];
      [next addObjectsFromArray:e.children];
    }
    level = next;
  }
#endif
  _extra = @{@"self" : @(me.state), @"springboard" : @(_springboard.state), @"ids" : ids};
  return nil;
}

#if TARGET_OS_TV
// An Apple TV's Siri Remote: a button pressed (for ms, a long press).
- (NSString *)remote:(NSDictionary *)msg {
  NSDictionary *buttons = @{
    @"up" : @(XCUIRemoteButtonUp),
    @"down" : @(XCUIRemoteButtonDown),
    @"left" : @(XCUIRemoteButtonLeft),
    @"right" : @(XCUIRemoteButtonRight),
    @"select" : @(XCUIRemoteButtonSelect),
    @"menu" : @(XCUIRemoteButtonMenu),
    @"play_pause" : @(XCUIRemoteButtonPlayPause),
    @"home" : @(XCUIRemoteButtonHome),
  };
  NSNumber *b = buttons[msg[@"name"]];
  if (!b) return @"remote: up, down, left, right, select, menu, play_pause or home";
  double ms = [msg[@"ms"] doubleValue];
  if (ms > 0) [XCUIRemote.sharedRemote pressButton:b.integerValue forDuration:ms / 1000];
  else [XCUIRemote.sharedRemote pressButton:b.integerValue];
  return nil;
}
#endif

// Fingers on the screen, as ratios of the device's native portrait.
- (NSString *)gesture:(NSDictionary *)msg {
  NSArray *paths = msg[@"paths"];
  if (![paths isKindOfClass:NSArray.class] || paths.count == 0) return @"gesture: no paths";
  Class recordClass = NSClassFromString(@"XCSynthesizedEventRecord");
  Class pathClass = NSClassFromString(@"XCPointerEventPath");
  if (!recordClass || !pathClass) return @"gesture: this XCTest has no event synthesis";
  // In the device's own portrait (the framebuffer's), whichever way it's
  // turned: the host maps what you see onto it, as it does touches.
  CGRect frame = _springboard.frame;
  CGSize screen = CGSizeMake(MIN(frame.size.width, frame.size.height), MAX(frame.size.width, frame.size.height));
  // A foldable's inner screen: its display (XCTest's displayID is the
  // screen's screenID) and its framebuffer's size, from the host. Display 0
  // is the main screen.
  NSUInteger display = [msg[@"display"] unsignedIntegerValue];
  if ([msg[@"w"] doubleValue] > 0 && [msg[@"h"] doubleValue] > 0) screen = CGSizeMake([msg[@"w"] doubleValue], [msg[@"h"] doubleValue]);
  NSInteger orientation = 1 /* portrait */;
  id record = ((id(*)(id, SEL, NSString *, NSUInteger, NSInteger))objc_msgSend)(
      [recordClass alloc], NSSelectorFromString(@"initWithName:displayID:interfaceOrientation:"), @"Hammock gesture", display,
      orientation);
  for (NSArray *samples in paths) {
    if (![samples isKindOfClass:NSArray.class] || samples.count == 0) return @"gesture: empty path";
    id path = nil;
    double last = 0;
    for (NSDictionary *s in samples) {
      CGPoint p = CGPointMake([s[@"x"] doubleValue] * screen.width, [s[@"y"] doubleValue] * screen.height);
      double t = [s[@"t"] doubleValue] / 1000.0;
      if (!path) {
        path = ((id(*)(id, SEL, CGPoint, double))objc_msgSend)([pathClass alloc],
                                                                NSSelectorFromString(@"initForTouchAtPoint:offset:"), p, t);
      } else {
        ((void (*)(id, SEL, CGPoint, double))objc_msgSend)(path, NSSelectorFromString(@"moveToPoint:atOffset:"), p, t);
      }
      last = t;
    }
    ((void (*)(id, SEL, double))objc_msgSend)(path, NSSelectorFromString(@"liftUpAtOffset:"), last + 0.01);
    ((void (*)(id, SEL, id))objc_msgSend)(record, NSSelectorFromString(@"addPointerEventPath:"), path);
  }
  NSError *error = nil;
  BOOL ok = ((BOOL(*)(id, SEL, NSError **))objc_msgSend)(record, NSSelectorFromString(@"synthesizeWithError:"), &error);
  return ok ? nil : (error.localizedDescription ?: @"gesture: synthesis failed");
}

// A hardware button (a real device: a simulator's go through Indigo).
- (NSString *)button:(NSString *)name {
  XCUIDevice *d = XCUIDevice.sharedDevice;
  if ([name isEqual:@"home"]) {
    [d pressButton:XCUIDeviceButtonHome];
#if !TARGET_OS_SIMULATOR
  } else if ([name isEqual:@"volume_up"]) {
    [d pressButton:XCUIDeviceButtonVolumeUp];
  } else if ([name isEqual:@"volume_down"]) {
    [d pressButton:XCUIDeviceButtonVolumeDown];
#endif
  } else if ([name isEqual:@"lock"] || [name isEqual:@"side"]) {
    SEL lock = NSSelectorFromString(@"pressLockButton");
    if (![d respondsToSelector:lock]) return @"button: this XCTest can't press the side button";
    ((void (*)(id, SEL))objc_msgSend)(d, lock);
#if !TARGET_OS_TV
  } else if ([name isEqual:@"siri"]) {
    [d.siriService activateWithVoiceRecognitionText:@""];
#endif
  } else {
    return @"button: home, lock, side, siri, volume_up or volume_down";
  }
  return nil;
}

// Text into whatever has the keyboard's focus, in whichever app: XCTest's
// private text-input event path (as WebDriverAgent types), which needs no
// target element. A simulator types through Indigo instead.
- (NSString *)typeText:(NSString *)text {
  if (![text isKindOfClass:NSString.class] || !text.length) return @"type: no text";
  Class recordClass = NSClassFromString(@"XCSynthesizedEventRecord");
  Class pathClass = NSClassFromString(@"XCPointerEventPath");
  SEL forText = NSSelectorFromString(@"initForTextInput");
  SEL type = NSSelectorFromString(@"typeText:atOffset:typingSpeed:shouldRedact:");
  if (!recordClass || ![pathClass instancesRespondToSelector:forText] || ![pathClass instancesRespondToSelector:type])
    return @"type: this XCTest can't type";
  id record = ((id(*)(id, SEL, NSString *, NSUInteger, NSInteger))objc_msgSend)(
      [recordClass alloc], NSSelectorFromString(@"initWithName:displayID:interfaceOrientation:"), @"Hammock text", 0,
      1 /* portrait */);
  id path = ((id(*)(id, SEL))objc_msgSend)([pathClass alloc], forText);
  ((void (*)(id, SEL, NSString *, double, NSUInteger, BOOL))objc_msgSend)(path, type, text, 0, 60, NO);
  ((void (*)(id, SEL, id))objc_msgSend)(record, NSSelectorFromString(@"addPointerEventPath:"), path);
  NSError *error = nil;
  BOOL ok = ((BOOL(*)(id, SEL, NSError **))objc_msgSend)(record, NSSelectorFromString(@"synthesizeWithError:"), &error);
  return ok ? nil : (error.localizedDescription ?: @"type: synthesis failed");
}

// The screen as the device shows it, as JPEG (or PNG with "png": true):
// a real device's picture when nothing better is streaming it.
- (NSString *)screenshot:(NSDictionary *)msg {
  XCUIScreenshot *shot = XCUIScreen.mainScreen.screenshot;
  NSData *data = [msg[@"png"] boolValue] ? shot.PNGRepresentation
                                          : UIImageJPEGRepresentation(shot.image, [msg[@"quality"] doubleValue] ?: 0.7);
  if (!data) return @"screenshot: none";
  _extra = @{@"image" : [data base64EncodedStringWithOptions:0], @"png" : @([msg[@"png"] boolValue])};
  return nil;
}

// The frontmost app's accessibility tree (or the app "bundle" names), for
// agents: each element's type, label, identifier, value and frame (points),
// with its children.
- (NSString *)tree:(NSString *)bundle {
  XCUIApplication *app = [bundle isKindOfClass:NSString.class] && bundle.length
                             ? [[XCUIApplication alloc] initWithBundleIdentifier:bundle]
                             : [self frontmostApp];
  NSError *error = nil;
  id<XCUIElementSnapshot> root = [app snapshotWithError:&error];
  if (!root) return error.localizedDescription ?: @"tree: no snapshot of the app";
  _extra = @{@"tree" : [self node:root depth:0]};
  return nil;
}

- (NSDictionary *)node:(id<XCUIElementSnapshot>)e depth:(int)depth {
  CGRect f = e.frame;
  NSMutableDictionary *n = [@{
    @"type" : typeName(e.elementType),
    @"frame" : @{@"x" : @(f.origin.x), @"y" : @(f.origin.y), @"w" : @(f.size.width), @"h" : @(f.size.height)},
  } mutableCopy];
  if (e.label.length) n[@"label"] = e.label;
  if (e.identifier.length) n[@"identifier"] = e.identifier;
  if (e.title.length) n[@"title"] = e.title;
  if (e.placeholderValue.length) n[@"placeholder"] = e.placeholderValue;
  id value = e.value;
  if ([value isKindOfClass:NSString.class] || [value isKindOfClass:NSNumber.class]) n[@"value"] = [value description];
  if (!e.isEnabled) n[@"enabled"] = @NO;
  if (e.isSelected) n[@"selected"] = @YES;
  if (depth < 60 && e.children.count) {
    NSMutableArray *kids = [NSMutableArray array];
    for (id<XCUIElementSnapshot> c in e.children) [kids addObject:[self node:c depth:depth + 1]];
    n[@"children"] = kids;
  }
  return n;
}

// The app in front: XCTest's own accessibility client names it (private,
// as WebDriverAgent uses it), else the home screen.
- (XCUIApplication *)frontmostApp {
  Class client = NSClassFromString(@"XCAXClient_iOS");
  SEL shared = NSSelectorFromString(@"sharedClient"), active = NSSelectorFromString(@"activeApplications");
  SEL withPID = NSSelectorFromString(@"applicationWithPID:");
  if (client && [client respondsToSelector:shared] && [XCUIApplication respondsToSelector:withPID]) {
    id c = ((id(*)(id, SEL))objc_msgSend)(client, shared);
    NSArray *apps = [c respondsToSelector:active] ? ((id(*)(id, SEL))objc_msgSend)(c, active) : nil;
    for (id app in apps) {
      pid_t pid = 0;
      @try {
        pid = [[app valueForKey:@"processIdentifier"] intValue];
      } @catch (NSException *e) {
        continue;
      }
      if (pid <= 0) continue;
      XCUIApplication *a = ((id(*)(id, SEL, pid_t))objc_msgSend)(XCUIApplication.class, withPID, pid);
      // The home screen is listed too, behind the app: the app first.
      NSString *bundle = nil;
      @try {
        bundle = [a valueForKey:@"bundleID"];
      } @catch (NSException *e) {
      }
      if (a && ![bundle isEqual:@"com.apple.springboard"]) return a;
    }
  }
  XCUIApplication *a = [self frontmostAppByBundle];
  return a ?: _springboard;
}

// The same in a newer XCTest (a real device's, Xcode 27), which has no
// sharedClient or applicationWithPID: the device's accessibility interface
// lists the foreground apps' processes, and the application monitor names
// each one's bundle.
- (XCUIApplication *)frontmostAppByBundle {
  XCUIDevice *device = XCUIDevice.sharedDevice;
  SEL interface = NSSelectorFromString(@"accessibilityInterface"), monitorSel = NSSelectorFromString(@"applicationMonitor");
  SEL foreground = NSSelectorFromString(@"activeForegroundApplications"), active = NSSelectorFromString(@"activeApplications");
  SEL withPID = NSSelectorFromString(@"applicationProcessWithPID:");
  if (![device respondsToSelector:interface]) return nil;
  id ax = ((id(*)(id, SEL))objc_msgSend)(device, interface);
  NSArray *apps = [ax respondsToSelector:foreground] ? ((id(*)(id, SEL))objc_msgSend)(ax, foreground)
                  : [ax respondsToSelector:active]   ? ((id(*)(id, SEL))objc_msgSend)(ax, active)
                                                     : nil;
  id monitor = [device respondsToSelector:monitorSel] ? ((id(*)(id, SEL))objc_msgSend)(device, monitorSel) : nil;
  if (!monitor) {
    Class m = NSClassFromString(@"XCUIApplicationMonitor");
    SEL shared = NSSelectorFromString(@"sharedMonitor");
    if ([m respondsToSelector:shared]) monitor = ((id(*)(id, SEL))objc_msgSend)(m, shared);
  }
  if (![monitor respondsToSelector:withPID]) return nil;
  for (id app in apps) {
    pid_t pid = 0;
    @try {
      pid = [[app valueForKey:@"processIdentifier"] intValue];
    } @catch (NSException *e) {
      continue;
    }
    if (pid <= 0) continue;
    id process = ((id(*)(id, SEL, pid_t))objc_msgSend)(monitor, withPID, pid);
    NSString *bundle = nil;
    @try {
      bundle = [process valueForKey:@"bundleID"];
    } @catch (NSException *e) {
    }
    if (bundle.length && ![bundle isEqual:@"com.apple.springboard"]) {
      return [[XCUIApplication alloc] initWithBundleIdentifier:bundle];
    }
  }
  return nil;
}

// What's at a point, for a design note's pin: the smallest element whose
// frame holds it, in the frontmost app's accessibility tree.
- (NSString *)describe:(NSDictionary *)msg {
  XCUIApplication *app = [self frontmostApp];
  NSError *error = nil;
  id<XCUIElementSnapshot> root = [app snapshotWithError:&error];
  if (!root) return error.localizedDescription ?: @"describe: no snapshot of the app";
  CGRect screen = root.frame;
  CGPoint p = CGPointMake(screen.origin.x + [msg[@"x"] doubleValue] * screen.size.width,
                          screen.origin.y + [msg[@"y"] doubleValue] * screen.size.height);
  id<XCUIElementSnapshot> best = nil;
  NSArray<NSString *> *bestPath = @[];
  double bestArea = INFINITY;
  // Depth first, children in order: of equal frames, the deeper and later
  // wins (a label over its cell).
  NSMutableArray *stack = [NSMutableArray arrayWithObject:@[ root, @[] ]];
  while (stack.count) {
    NSArray *top = stack.lastObject;
    [stack removeLastObject];
    id<XCUIElementSnapshot> e = top[0];
    NSArray<NSString *> *path = top[1];
    CGRect f = e.frame;
    if (!CGRectContainsPoint(f, p) || f.size.width <= 0 || f.size.height <= 0) continue;
    double area = f.size.width * f.size.height;
    if (area <= bestArea && e.elementType != XCUIElementTypeApplication) {
      best = e;
      bestArea = area;
      bestPath = path;
    }
    NSArray *inner = [path arrayByAddingObject:typeName(e.elementType)];
    for (id<XCUIElementSnapshot> c in e.children.reverseObjectEnumerator) [stack addObject:@[ c, inner ]];
  }
  NSMutableDictionary *el = nil;
  if (best) {
    CGRect f = best.frame;
    el = [@{
      @"type" : typeName(best.elementType),
      @"label" : best.label ?: @"",
      @"identifier" : best.identifier ?: @"",
      @"title" : best.title ?: @"",
      @"placeholder" : best.placeholderValue ?: @"",
      @"enabled" : @(best.isEnabled),
      @"selected" : @(best.isSelected),
      @"frame" : @{@"x" : @(f.origin.x - screen.origin.x), @"y" : @(f.origin.y - screen.origin.y), @"w" : @(f.size.width), @"h" : @(f.size.height)},
      @"screen" : @{@"w" : @(screen.size.width), @"h" : @(screen.size.height)},
      // The last few it's in, past the window.
      @"path" : bestPath.count > 4 ? [bestPath subarrayWithRange:NSMakeRange(bestPath.count - 4, 4)] : bestPath,
    } mutableCopy];
    id value = best.value;
    if ([value isKindOfClass:NSString.class] || [value isKindOfClass:NSNumber.class]) el[@"value"] = [value description];
    NSString *bundle = nil;
    @try {
      bundle = [app valueForKey:@"bundleID"];
    } @catch (NSException *e) {
    }
    if (bundle) el[@"app"] = bundle;
  }
  _extra = @{@"element" : el ?: NSNull.null};
  return nil;
}

@end

// XCUIElementType's names, for people and agents.
static NSString *typeName(XCUIElementType t) {
  static NSArray *names;
  static dispatch_once_t once;
  dispatch_once(&once, ^{
    names = @[
      @"Any", @"Other", @"Application", @"Group", @"Window", @"Sheet", @"Drawer", @"Alert", @"Dialog", @"Button", @"RadioButton",
      @"RadioGroup", @"CheckBox", @"DisclosureTriangle", @"PopUpButton", @"ComboBox", @"MenuButton", @"ToolbarButton", @"Popover",
      @"Keyboard", @"Key", @"NavigationBar", @"TabBar", @"TabGroup", @"Toolbar", @"StatusBar", @"Table", @"TableRow", @"TableColumn",
      @"Outline", @"OutlineRow", @"Browser", @"CollectionView", @"Slider", @"PageIndicator", @"ProgressIndicator",
      @"ActivityIndicator", @"SegmentedControl", @"Picker", @"PickerWheel", @"Switch", @"Toggle", @"Link", @"Image", @"Icon",
      @"SearchField", @"ScrollView", @"ScrollBar", @"StaticText", @"TextField", @"SecureTextField", @"DatePicker", @"TextView",
      @"Menu", @"MenuItem", @"MenuBar", @"MenuBarItem", @"Map", @"WebView", @"IncrementArrow", @"DecrementArrow", @"Timeline",
      @"RatingIndicator", @"ValueIndicator", @"SplitGroup", @"Splitter", @"RelevanceIndicator", @"ColorWell", @"HelpTag", @"Matte",
      @"DockItem", @"Ruler", @"RulerMarker", @"Grid", @"LevelIndicator", @"Cell", @"LayoutArea", @"LayoutItem", @"Handle",
      @"Stepper", @"Tab", @"TouchBar", @"StatusItem"
    ];
  });
  return (NSUInteger)t < names.count ? names[t] : [NSString stringWithFormat:@"Type%ld", (long)t];
}
