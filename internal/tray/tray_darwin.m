//go:build darwin

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

extern void goTrayOpenDashboard(void);
extern void goTrayToggleSpeed(void);
extern void goTrayToggleAutostart(void);
extern void goTrayReconnect(void);
extern void goTrayQuit(void);

@interface FTMDelegate : NSObject <NSApplicationDelegate, NSPopoverDelegate>
@property (strong) NSStatusItem *statusItem;
@property (strong) NSPopover *popover;
@property (strong) WKWebView *webView;
@property (strong) NSMenu *contextMenu;
@property (strong) NSMenuItem *speedMenuItem;
@property (strong) NSMenuItem *autostartMenuItem;
@property (strong) NSString *popoverURL;
@property (strong) NSData *iconData;
@property (strong) id eventMonitor;
@property (assign) BOOL initialShowSpeed;
@property (assign) BOOL initialAutostart;
@end

static FTMDelegate *gDelegate = nil;

@implementation FTMDelegate

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    // Pure menu-bar accessory app: no Dock icon.
    [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];

    self.statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
    NSStatusBarButton *btn = self.statusItem.button;
    if (self.iconData != nil) {
        NSImage *img = [[NSImage alloc] initWithData:self.iconData];
        [img setSize:NSMakeSize(17, 17)];
        [img setTemplate:YES];
        btn.image = img;
        btn.imagePosition = NSImageLeft;
    }
    btn.font = [NSFont monospacedDigitSystemFontOfSize:11.5 weight:NSFontWeightMedium];
    btn.toolTip = @"FlClash Traffic Monitor";
    btn.target = self;
    btn.action = @selector(handleStatusClick:);
    [btn sendActionOn:(NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp)];

    // Build native right-click context menu.
    self.contextMenu = [[NSMenu alloc] initWithTitle:@"FlClash Traffic Monitor"];

    NSMenuItem *openItem = [[NSMenuItem alloc] initWithTitle:@"打开完整流量看板"
                                                      action:@selector(menuOpenDashboard:)
                                               keyEquivalent:@""];
    openItem.target = self;
    [self.contextMenu addItem:openItem];

    NSMenuItem *popItem = [[NSMenuItem alloc] initWithTitle:@"显示/隐藏小面板"
                                                     action:@selector(togglePopover:)
                                              keyEquivalent:@""];
    popItem.target = self;
    [self.contextMenu addItem:popItem];

    [self.contextMenu addItem:[NSMenuItem separatorItem]];

    self.speedMenuItem = [[NSMenuItem alloc] initWithTitle:@"菜单栏显示实时网速"
                                                    action:@selector(menuToggleSpeed:)
                                             keyEquivalent:@""];
    self.speedMenuItem.target = self;
    self.speedMenuItem.state = self.initialShowSpeed ? NSControlStateValueOn : NSControlStateValueOff;
    [self.contextMenu addItem:self.speedMenuItem];

    self.autostartMenuItem = [[NSMenuItem alloc] initWithTitle:@"开机自动启动"
                                                        action:@selector(menuToggleAutostart:)
                                                 keyEquivalent:@""];
    self.autostartMenuItem.target = self;
    self.autostartMenuItem.state = self.initialAutostart ? NSControlStateValueOn : NSControlStateValueOff;
    [self.contextMenu addItem:self.autostartMenuItem];

    NSMenuItem *reconnItem = [[NSMenuItem alloc] initWithTitle:@"重新检测 FlClash 控制器"
                                                        action:@selector(menuReconnect:)
                                                 keyEquivalent:@""];
    reconnItem.target = self;
    [self.contextMenu addItem:reconnItem];

    [self.contextMenu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *quitItem = [[NSMenuItem alloc] initWithTitle:@"退出 FlClash Traffic Monitor"
                                                      action:@selector(menuQuit:)
                                               keyEquivalent:@"q"];
    quitItem.target = self;
    [self.contextMenu addItem:quitItem];

    // Setup translucent native NSPopover with WKWebView.
    [self setupPopover];
}

- (void)setupPopover {
    NSRect frame = NSMakeRect(0, 0, 368, 504);
    NSVisualEffectView *effectView = [[NSVisualEffectView alloc] initWithFrame:frame];
    effectView.material = NSVisualEffectMaterialPopover;
    effectView.blendingMode = NSVisualEffectBlendingModeBehindWindow;
    effectView.state = NSVisualEffectStateActive;
    effectView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;

    WKWebViewConfiguration *wkCfg = [[WKWebViewConfiguration alloc] init];
    self.webView = [[WKWebView alloc] initWithFrame:frame configuration:wkCfg];
    self.webView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    [self.webView setValue:@(NO) forKey:@"drawsBackground"];
    [effectView addSubview:self.webView];

    NSViewController *vc = [[NSViewController alloc] init];
    vc.view = effectView;

    self.popover = [[NSPopover alloc] init];
    self.popover.contentSize = frame.size;
    self.popover.behavior = NSPopoverBehaviorTransient;
    self.popover.animates = YES;
    self.popover.contentViewController = vc;
    self.popover.delegate = self;

    NSURL *url = [NSURL URLWithString:self.popoverURL];
    if (url != nil) {
        [self.webView loadRequest:[NSURLRequest requestWithURL:url]];
    }
}

- (void)handleStatusClick:(id)sender {
    NSEvent *event = [NSApp currentEvent];
    if (event != nil && (event.type == NSEventTypeRightMouseUp || (event.modifierFlags & NSEventModifierFlagControl))) {
        if (self.popover.isShown) {
            [self closePopover];
        }
        NSStatusBarButton *btn = self.statusItem.button;
        if (btn != nil) {
            [self.contextMenu popUpMenuPositioningItem:nil
                                            atLocation:NSMakePoint(0, btn.bounds.size.height + 4)
                                                inView:btn];
        }
        return;
    }
    [self togglePopover:sender];
}

- (void)togglePopover:(id)sender {
    if (self.popover.isShown) {
        [self closePopover];
    } else {
        [self showPopover];
    }
}

- (void)showPopover {
    NSStatusBarButton *btn = self.statusItem.button;
    if (btn == nil) return;

    if (self.webView.URL == nil && self.popoverURL != nil) {
        [self.webView loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:self.popoverURL]]];
    }

    [NSApp activateIgnoringOtherApps:YES];
    [self.popover showRelativeToRect:btn.bounds ofView:btn preferredEdge:NSRectEdgeMinY];

    __weak typeof(self) weakSelf = self;
    if (self.eventMonitor == nil) {
        self.eventMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:(NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown)
                                                                   handler:^(NSEvent *e) {
            if (weakSelf.popover.isShown) {
                [weakSelf closePopover];
            }
        }];
    }
}

- (void)closePopover {
    [self.popover performClose:nil];
    if (self.eventMonitor != nil) {
        [NSEvent removeMonitor:self.eventMonitor];
        self.eventMonitor = nil;
    }
}

- (void)popoverDidClose:(NSNotification *)notification {
    if (self.eventMonitor != nil) {
        [NSEvent removeMonitor:self.eventMonitor];
        self.eventMonitor = nil;
    }
}

- (void)menuOpenDashboard:(id)sender { goTrayOpenDashboard(); }
- (void)menuToggleSpeed:(id)sender { goTrayToggleSpeed(); }
- (void)menuToggleAutostart:(id)sender { goTrayToggleAutostart(); }
- (void)menuReconnect:(id)sender { goTrayReconnect(); }
- (void)menuQuit:(id)sender {
    goTrayQuit();
    [NSApp terminate:nil];
}

@end

void ftm_run_tray(const void *iconBytes, int iconLen, const char *popoverURL, int showSpeed, int autostart) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        gDelegate = [[FTMDelegate alloc] init];
        if (iconBytes != NULL && iconLen > 0) {
            gDelegate.iconData = [NSData dataWithBytes:iconBytes length:iconLen];
        }
        if (popoverURL != NULL) {
            gDelegate.popoverURL = [NSString stringWithUTF8String:popoverURL];
        }
        gDelegate.initialShowSpeed = (showSpeed != 0);
        gDelegate.initialAutostart = (autostart != 0);
        [NSApp setDelegate:gDelegate];
        [NSApp run];
    }
}

void ftm_update_display(const char *title, const char *tooltip) {
    NSString *nsTitle = title ? [NSString stringWithUTF8String:title] : @"";
    NSString *nsTip = tooltip ? [NSString stringWithUTF8String:tooltip] : @"";
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gDelegate == nil || gDelegate.statusItem == nil) return;
        NSStatusBarButton *btn = gDelegate.statusItem.button;
        btn.title = nsTitle;
        btn.toolTip = nsTip;
    });
}

void ftm_update_menu_state(int showSpeed, int autostart) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gDelegate == nil) return;
        gDelegate.speedMenuItem.state = showSpeed ? NSControlStateValueOn : NSControlStateValueOff;
        gDelegate.autostartMenuItem.state = autostart ? NSControlStateValueOn : NSControlStateValueOff;
    });
}

void ftm_quit_tray(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp terminate:nil];
    });
}
