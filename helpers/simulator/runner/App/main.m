// Hammock Helper's entry point. On a real device the helper is also the
// UI-test runner's host, in place of Apple's XCTRunner app, so only one app
// sits on the home screen:
//
// - Launched by XCTest (xcodebuild test-without-building, through
//   testmanagerd), it does what XCTRunner does: holds a process assertion so
//   it keeps running while other apps are in front, and hands the process to
//   XCTest's _XCTestMain, which loads the test bundle in its PlugIns
//   (Tests/Runner.m) and runs it.
// - Opened from the home screen, it's the helper's own screen
//   (HelperApp.swift).
//
// XCTest isn't linked: it's on the device's developer disk image, present
// only with Developer Mode on, so it's loaded here when it's there.
#import <UIKit/UIKit.h>
#import <dlfcn.h>
#import <objc/message.h>

// HelperApp.swift: the helper's own UI.
extern int HMKHelperMain(void);

static void (*xctestMain)(id configuration);

// Whether XCTest launched this process to run tests, as XCTRunner decides.
static BOOL launchedForTests(void) {
  if (!dlopen("@rpath/XCTest.framework/XCTest", RTLD_NOW)) return NO;
  Class driver = NSClassFromString(@"XCTestDriver");
  SEL specifies = NSSelectorFromString(@"environmentSpecifiesTestConfiguration");
  if (!driver || ![driver respondsToSelector:specifies]) return NO;
  if (!((BOOL(*)(id, SEL))objc_msgSend)(driver, specifies)) return NO;
  xctestMain = (void (*)(id))dlsym(RTLD_DEFAULT, "_XCTestMain");
  return xctestMain != NULL;
}

@interface HMKRunnerDelegate : UIResponder <UIApplicationDelegate, UIWindowSceneDelegate>
@property(nonatomic, strong) id assertion;
@property(nonatomic, strong) UIWindow *window;
@end

@implementation HMKRunnerDelegate

// UIKit needs a scene, even while tests run: an empty window, as XCTRunner has.
- (UISceneConfiguration *)application:(UIApplication *)app
    configurationForConnectingSceneSession:(UISceneSession *)session
                                   options:(UISceneConnectionOptions *)options {
  UISceneConfiguration *c = [UISceneConfiguration configurationWithName:nil sessionRole:session.role];
  c.delegateClass = HMKRunnerDelegate.class;
  return c;
}

- (void)scene:(UIScene *)scene willConnectToSession:(UISceneSession *)session options:(UISceneConnectionOptions *)options {
  if (![scene isKindOfClass:UIWindowScene.class]) return;
  self.window = [[UIWindow alloc] initWithWindowScene:(UIWindowScene *)scene];
  self.window.rootViewController = [UIViewController new];
  [self.window makeKeyAndVisible];
}

- (BOOL)application:(UIApplication *)app didFinishLaunchingWithOptions:(NSDictionary *)options {
  // Keep running in the background while the app under test is in front
  // (XCTRunner's own assertion: flags 1, reason 4).
  dlopen("/System/Library/PrivateFrameworks/AssertionServices.framework/AssertionServices", RTLD_NOW);
  Class bks = NSClassFromString(@"BKSProcessAssertion");
  SEL init = NSSelectorFromString(@"initWithPID:flags:reason:name:");
  if (bks && [bks instancesRespondToSelector:init]) {
    self.assertion = ((id(*)(id, SEL, int, unsigned, unsigned, NSString *))objc_msgSend)([bks alloc], init, getpid(), 1, 4,
                                                                                         @"Hammock Helper");
    SEL acquire = NSSelectorFromString(@"acquire");
    if ([self.assertion respondsToSelector:acquire]) ((void (*)(id, SEL))objc_msgSend)(self.assertion, acquire);
  }
  CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
    xctestMain(nil);
  });
  return YES;
}

@end

int main(int argc, char *argv[]) {
  @autoreleasepool {
    if (launchedForTests()) return UIApplicationMain(argc, argv, nil, NSStringFromClass(HMKRunnerDelegate.class));
  }
  return HMKHelperMain();
}
