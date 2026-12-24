// Shows a file in a Quick Look preview view, and prints what the view displays:
//   text TEXT        a text view
//   html TEXT WIDTHS a web view, with the widths of the images in the page
//   remote           a view that another process draws, such as an image or PDF. Its pixels can't be read
//                    without permission to record the screen.
//   none             the icon that Quick Look shows for a file without a preview
// Usage: preview FILE

#import <AppKit/AppKit.h>
#import <Quartz/Quartz.h>
#import <WebKit/WebKit.h>

static NSView *find(NSView *view, Class class) {
    if (class != Nil && [view isKindOfClass:class]) {
        return view;
    }
    for (NSView *subview in view.subviews) {
        NSView *found = find(subview, class);
        if (found != nil) {
            return found;
        }
    }
    return nil;
}

static void dump(NSView *view, int depth) {
    fprintf(stderr, "%*s%s\n", depth * 2, "", view.className.UTF8String);
    for (NSView *subview in view.subviews) {
        dump(subview, depth + 1);
    }
}

static void runFor(NSTimeInterval seconds) {
    [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:seconds]];
}

static NSString *describe(NSView *view) {
    NSTextView *text = (NSTextView *)find(view, NSTextView.class);
    if (text.string.length > 0) {
        return [@"text " stringByAppendingString:text.string];
    }
    WKWebView *web = (WKWebView *)find(view, WKWebView.class);
    if (web != nil && !web.loading) {
        __block NSString *content;
        [web evaluateJavaScript:@"document.readyState == 'complete' && document.body.innerText ?"
                                 "[document.body.innerText.trim(), ...[...document.images].map(i => i.naturalWidth)]"
                                 ".join(' ') : null"
              completionHandler:^(id result, NSError *error) {
                  if ([result isKindOfClass:NSString.class]) {
                      content = result;
                  }
              }];
        runFor(0.2);
        return content == nil ? nil : [@"html " stringByAppendingString:content];
    }
    return find(view, NSClassFromString(@"NSRemoteView")) == nil ? nil : @"remote";
}

int main(int argc, char *argv[]) {
    @autoreleasepool {
        if (argc != 2) {
            return 2;
        }
        [NSApplication sharedApplication];
        NSApp.activationPolicy = NSApplicationActivationPolicyAccessory;
        NSRect frame = NSMakeRect(0, 0, 400, 300);
        NSWindow *window = [[NSWindow alloc] initWithContentRect:frame
                                                       styleMask:NSWindowStyleMaskBorderless
                                                         backing:NSBackingStoreBuffered
                                                           defer:NO];
        window.releasedWhenClosed = NO;
        QLPreviewView *view = [[QLPreviewView alloc] initWithFrame:frame style:QLPreviewViewStyleNormal];
        window.contentView = view;
        [window orderFrontRegardless];
        view.previewItem = [NSURL fileURLWithPath:@(argv[1])];

        // The icon is only the result if nothing replaces it.
        NSString *result;
        int icon = 0;
        for (int i = 0; i < 300 && result == nil && icon < 30; i++) {
            runFor(0.1);
            result = describe(view);
            icon = find(view, NSClassFromString(@"QLLayerBasedPreviewContainerView")) == nil ? 0 : icon + 1;
        }
        if (result == nil && icon > 0) {
            result = @"none";
        }
        if (result == nil) {
            fprintf(stderr, "timed out with these views:\n");
            dump(view, 0);
        } else {
            printf("%s\n", result.UTF8String);
        }
        [view close];
        return result == nil;
    }
}
