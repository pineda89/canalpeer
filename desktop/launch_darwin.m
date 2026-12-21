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



