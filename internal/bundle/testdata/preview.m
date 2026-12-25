// Shows a file in a Quick Look preview view, and prints what the view displays:
//   text TEXT        a text view
//   html TEXT WIDTHS a web view, with the widths of the images in the page
//   remote           a view that another process draws, such as an image or PDF. With permission to record
//                    the screen, which its pixels require, PNG is a picture of the window.
//   none             the icon that Quick Look shows for a file without a preview
// Usage: preview FILE PNG

#import <AppKit/AppKit.h>
#import <Quartz/Quartz.h>
#import <WebKit/WebKit.h>
#import <dlfcn.h>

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

// capture returns the contents of a window in sRGB.
static NSBitmapImageRep *capture(NSWindow *window) {
    // ScreenCaptureKit replaces this function, which newer SDKs don't declare, but it can ask the user to
    // confirm the recording.
    CGImageRef (*createImage)(CGRect, uint32_t, uint32_t, uint32_t) = dlsym(RTLD_DEFAULT, "CGWindowListCreateImage");
    if (createImage == NULL) {
        return nil;
    }
    CGImageRef image = createImage(CGRectNull, kCGWindowListOptionIncludingWindow, (uint32_t)window.windowNumber,
                                   kCGWindowImageBoundsIgnoreFraming);
    if (image == NULL) {
        return nil;
    }
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:image];
    CGImageRelease(image);
    return [rep bitmapImageRepByConvertingToColorSpace:NSColorSpace.sRGBColorSpace
                                       renderingIntent:NSColorRenderingIntentDefault];
}

// isBlank returns whether every pixel has the same color.
static BOOL isBlank(NSBitmapImageRep *rep) {
    NSUInteger first[5] = {0}, pixel[5] = {0};
    [rep getPixel:first atX:0 y:0];
    for (NSInteger y = 0; y < rep.pixelsHigh; y++) {
        for (NSInteger x = 0; x < rep.pixelsWide; x++) {
            [rep getPixel:pixel atX:x y:y];
            if (memcmp(first, pixel, sizeof(first)) != 0) {
                return NO;
            }
        }
    }
    return YES;
}

// waitForPicture returns the contents of a window as a PNG after they stop changing. The other process can
// draw more than a second after its view appears.
static NSData *waitForPicture(NSWindow *window) {
    NSData *last;
    int same = 0;
    for (int i = 0; i < 50 && same < 5; i++) {
        runFor(0.2);
        NSBitmapImageRep *rep = capture(window);
        NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
        same = [png isEqualToData:last] && !isBlank(rep) ? same + 1 : 0;
        last = png;
    }
    return last;
}

int main(int argc, char *argv[]) {
    @autoreleasepool {
        if (argc != 3) {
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
        NSDate *start = NSDate.date;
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
            if ([result isEqualToString:@"remote"] && CGPreflightScreenCaptureAccess()) {
                NSMutableString *trace = [NSMutableString string];
                NSString *before;
                while (-start.timeIntervalSinceNow < (strstr(argv[1], "photo") || strstr(argv[1], "tall") ? 9 : 5)) {
                    NSBitmapImageRep *r = capture(window);
                    NSMutableString *now = [NSMutableString string];
                    NSInteger w = r.pixelsWide, h = r.pixelsHigh;
                    NSInteger at[4][2] = {{w / 4, h / 3}, {w * 3 / 4, h / 3}, {w / 4, h * 7 / 12}, {w / 2 - 1, h / 3}};
                    for (int k = 0; k < 4; k++) {
                        NSUInteger p[5] = {0};
                        [r getPixel:p atX:at[k][0] y:at[k][1]];
                        [now appendFormat:@" (%lu %lu %lu)", p[1], p[2], p[3]];
                    }
                    if (![now isEqualToString:before]) {
                        [trace appendFormat:@"%.2f%@ | ", -start.timeIntervalSinceNow, now];
                    }
                    before = now;
                    runFor(0.05);
                }
                [trace writeToFile:[@(argv[2]) stringByAppendingString:@".txt"] atomically:YES encoding:NSUTF8StringEncoding error:nil];
                NSData *png = waitForPicture(window);
                if (![png writeToFile:@(argv[2]) atomically:YES]) {
                    fprintf(stderr, "can't capture the window\n");
                    return 1;
                }
            }
            printf("%s\n", result.UTF8String);
        }
        [view close];
        return result == nil;
    }
}
