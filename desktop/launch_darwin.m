#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

extern char *goLauncherMessage(char *fn, char *arg);
extern void goLauncherClosed(void);

// The page calls these like the WebView2 bindings on Windows.
static NSString *const bridge =
	@"window.cpWatch = t => new Promise(r => { window._cpResolve = r;"
	@"  webkit.messageHandlers.cp.postMessage({fn: 'watch', arg: t}); });"
	@"window.cpDownload = () => webkit.messageHandlers.cp.postMessage({fn: 'download', arg: ''});"
	@"window.cpLicenses = () => webkit.messageHandlers.cp.postMessage({fn: 'licenses', arg: ''});"
	@"window.cpForget = id => webkit.messageHandlers.cp.postMessage({fn: 'forget', arg: id});"
	@"window.cpSetVpn = m => webkit.messageHandlers.cp.postMessage({fn: 'setVpn', arg: m});"
	@"window.cpSetUpload = l => webkit.messageHandlers.cp.postMessage({fn: 'setUpload', arg: l});"
	@"window.cpSetEngine = m => new Promise(r => { window._cpResolve = r;"
	@"  webkit.messageHandlers.cp.postMessage({fn: 'setEngine', arg: m}); });"
	// Several at once (logos): each reply resolves its own request.
	@"window._cpN = 0; window._cpWait = {};"
	@"window._cpListsDone = (n, r) => { const f = window._cpWait[n]; delete window._cpWait[n]; if (f) f(r); };"
	@"window.cpLists = req => new Promise(r => { const n = ++window._cpN; window._cpWait[n] = r;"
	@"  webkit.messageHandlers.cp.postMessage({fn: 'lists', arg: req, n: n}); });";

@interface CPLauncher : NSObject <WKScriptMessageHandler, NSWindowDelegate>
@property(strong) NSWindow *window;
@property(strong) WKWebView *web;
@end

static CPLauncher *launcher;

@implementation CPLauncher
- (void)userContentController:(WKUserContentController *)ucc didReceiveScriptMessage:(WKScriptMessage *)msg {
	NSDictionary *body = msg.body;
	if ([body[@"fn"] isEqualToString:@"lists"]) {
		NSString *arg = body[@"arg"];
		long n = [body[@"n"] longValue];
		WKWebView *web = self.web;
		dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
			char *reply = goLauncherMessage("lists", (char *)[arg UTF8String]);
			NSData *json = [NSJSONSerialization dataWithJSONObject:@[[NSString stringWithUTF8String:reply]] options:0 error:nil];
			free(reply);
			NSString *js = [NSString stringWithFormat:@"window._cpListsDone(%ld, %@[0])", n,
				[[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding]];
			dispatch_async(dispatch_get_main_queue(), ^{
				if (launcher.web == web) [web evaluateJavaScript:js completionHandler:nil]; // not a closed window's
			});
		});
		return;
	}
	char *reply = goLauncherMessage((char *)[body[@"fn"] UTF8String], (char *)[body[@"arg"] UTF8String]);
	if ([body[@"fn"] isEqualToString:@"watch"] || [body[@"fn"] isEqualToString:@"setEngine"]) {
		NSData *json = [NSJSONSerialization dataWithJSONObject:@[[NSString stringWithUTF8String:reply]] options:0 error:nil];
		NSString *arg = [[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding];
		[self.web evaluateJavaScript:[NSString stringWithFormat:@"window._cpResolve(%@[0])", arg] completionHandler:nil];
	}
	free(reply);
}

- (void)windowWillClose:(NSNotification *)n {
	// Out of the Dock again: while a channel plays, the player is the app's only icon.
	[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
	goLauncherClosed();
}
@end

void cpShowLauncher(char *html) {
	NSString *page = [NSString stringWithUTF8String:html];
	free(html);
	dispatch_async(dispatch_get_main_queue(), ^{
		launcher = [CPLauncher new];
		WKWebViewConfiguration *cfg = [WKWebViewConfiguration new];
		[cfg.userContentController addScriptMessageHandler:launcher name:@"cp"];
		[cfg.userContentController addUserScript:[[WKUserScript alloc] initWithSource:bridge
			injectionTime:WKUserScriptInjectionTimeAtDocumentStart forMainFrameOnly:YES]];
		NSRect frame = NSMakeRect(0, 0, 1040, 680);
		launcher.web = [[WKWebView alloc] initWithFrame:frame configuration:cfg];
		launcher.window = [[NSWindow alloc] initWithContentRect:frame
			styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable
			backing:NSBackingStoreBuffered defer:NO];
		launcher.window.title = @"CanalPeer";
		launcher.window.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
		launcher.window.releasedWhenClosed = NO;
		launcher.window.contentMinSize = NSMakeSize(720, 480);
		launcher.window.backgroundColor = [NSColor colorWithRed:0x0f/255.0 green:0x11/255.0 blue:0x15/255.0 alpha:1];
		launcher.window.contentView = launcher.web;
		launcher.window.delegate = launcher;
		[launcher.web loadHTMLString:page baseURL:nil];
		[launcher.window center];
		[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
		[launcher.window makeKeyAndOrderFront:nil];
		[NSApp activateIgnoringOtherApps:YES];
	});
}

void cpCloseLauncher(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[launcher.window close];
	});
}

// cpLauncherFrame measures the mini slot (x, y, w, h: points in the page) on
// screen: out[0..1] from the top-left of the main screen (where mpv's geometry
// counts once its window is up), out[2..3] from the top-left of the window's
// screen (where its --geometry counts), out[4..7] the visible area of that
// screen as out[0..1] count. Returns 0 without a window, else 1 |
// 2 when the window shows | 4 when the app has the keyboard.
int cpLauncherFrame(double x, double y, double w, double h, double *out) {
	__block int res = 0;
	dispatch_sync(dispatch_get_main_queue(), ^{
		NSWindow *win = launcher.window;
		if (!win || !launcher.web) return;
		NSRect page = [win convertRectToScreen:[launcher.web convertRect:launcher.web.bounds toView:nil]];
		double left = page.origin.x + x, top = page.origin.y + page.size.height - y; // Cocoa: y grows upwards
		NSScreen *main = NSScreen.screens.firstObject, *on = win.screen ?: main;
		out[0] = left;
		out[1] = NSMaxY(main.frame) - top;
		out[2] = left - on.frame.origin.x;
		out[3] = NSMaxY(on.frame) - top;
		NSRect v = on.visibleFrame;
		out[4] = v.origin.x;
		out[5] = NSMaxY(main.frame) - NSMaxY(v);
		out[6] = v.size.width;
		out[7] = v.size.height;
		res = 1;
		if (win.isVisible && !win.isMiniaturized && !NSApp.isHidden && win.isOnActiveSpace) res |= 2;
		if (NSApp.isActive) res |= 4;
	});
	return res;
}

void cpFocusLauncher(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp activateIgnoringOtherApps:YES];
		[launcher.window makeKeyWindow];
	});
}

// cpFocusPid hands the keyboard to another app of ours (the player).
void cpFocusPid(int pid) {
	dispatch_async(dispatch_get_main_queue(), ^{
		NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
		if (@available(macOS 14, *)) [NSApp yieldActivationToApplication:app];
		[app activateWithOptions:NSApplicationActivateAllWindows];
	});
}
