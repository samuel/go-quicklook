#import <AppKit/AppKit.h>
#import <PDFKit/PDFKit.h>
#import <QuickLookUI/QuickLookUI.h>
#import <WebKit/WebKit.h>

#import "_cgo_export.h"

// fail ends the app. The test shows its output.
#define fail(...) (printf(__VA_ARGS__), exit(1))

// waitFor waits until the condition is true. It's called outside of the main thread, and the condition on it.
static void waitFor(const char *what, BOOL (^condition)(void)) {
    for (int i = 0; i < 150; i++) {
        __block BOOL done;
        dispatch_sync(dispatch_get_main_queue(), ^{
            done = condition();
        });
        if (done) {
            return;
        }
        usleep(100000);
    }
    fail("timed out waiting for %s\n", what);
}

static void inBackground(void (^block)(void)) {
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), block);
}

static void onMain(void (^block)(void)) { dispatch_sync(dispatch_get_main_queue(), block); }

// returnToApp does what happens when the user goes to another app and back.
static void returnToApp(void) {
    [NSNotificationCenter.defaultCenter postNotificationName:NSApplicationDidBecomeActiveNotification object:NSApp];
}

static NSWindow *findWindow(NSString *title) {
    for (NSWindow *window in NSApp.windows) {
        if (window.visible && [window.title isEqual:title]) {
            return window;
        }
    }
    return nil;
}

// findViews returns the views of a class inside of a view.
static NSArray *findViews(NSView *view, Class class) {
    NSMutableArray *found = [NSMutableArray array];
    for (NSView *subview in view.subviews) {
        if ([subview isKindOfClass:class]) {
            [found addObject:subview];
        }
        [found addObjectsFromArray:findViews(subview, class)];
    }
    return found;
}

static NSBitmapImageRep *pictureOf(NSView *view) {
    NSBitmapImageRep *picture = [view bitmapImageRepForCachingDisplayInRect:view.bounds];
    [NSGraphicsContext saveGraphicsState];
    NSGraphicsContext.currentContext = [NSGraphicsContext graphicsContextWithBitmapImageRep:picture];
    [view.effectiveAppearance performAsCurrentDrawingAppearance:^{
        [NSColor.windowBackgroundColor setFill];
        NSRectFill(view.bounds);
    }];
    [NSGraphicsContext restoreGraphicsState];
    [view cacheDisplayInRect:view.bounds toBitmapImageRep:picture];
    return [picture bitmapImageRepByConvertingToColorSpace:NSColorSpace.sRGBColorSpace
                                           renderingIntent:NSColorRenderingIntentDefault];
}

static void writePictureAndExit(NSView *view) {
    NSData *png = [pictureOf(view) representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
    fwrite(png.bytes, 1, png.length, stdout);
    exit(0);
}

void chooseSetting(const char *value) {
    inBackground(^{
        waitFor("the app's window", ^{
            return (BOOL)(findWindow(@"GoqlTest") != nil);
        });
        onMain(^{
            NSView *view = findWindow(@"GoqlTest").contentView;
            NSArray<NSString *> *labels = [findViews(view, NSTextField.class) valueForKey:@"stringValue"];
            for (NSString *want in @[
                     @"Shows these files here and in Quick Look: goql test file", @"Shows these files only here: goql app file"
                 ]) {
                if (![labels containsObject:want]) {
                    fail("no label \"%s\" in: %s\n", want.UTF8String, labels.description.UTF8String);
                }
            }
            NSArray<NSButton *> *controls = findViews(findViews(view, NSGridView.class).firstObject, NSButton.class);
            int changed = 0;
            for (NSButton *control in controls) {
                if (![control isKindOfClass:NSPopUpButton.class]) {
                    [control performClick:nil];
                    changed++;
                    continue;
                }
                NSPopUpButton *menu = (NSPopUpButton *)control;
                NSInteger item = [menu indexOfItemWithRepresentedObject:@(value)];
                if (item >= 0) {
                    [menu selectItemAtIndex:item];
                    [menu sendAction:menu.action to:menu.target];
                    changed++;
                }
            }
            if (changed != 2) {
                fail("changed %d of %d controls instead of 2\n", changed, (int)controls.count);
            }

            changeFile("palette", "gray");
            returnToApp();
            NSMutableArray<NSString *> *shown = [NSMutableArray array];
            for (NSButton *control in controls) {
                [shown addObject:[control isKindOfClass:NSPopUpButton.class]
                                     ? ((NSPopUpButton *)control).titleOfSelectedItem
                                     : @(control.state).stringValue];
            }
            NSString *got = [shown componentsJoinedByString:@" "];
            if (![got isEqualToString:@"Gray 1 Off Black"]) {
                fail("after changing the file, the window shows: %s\n", got.UTF8String);
            }
            writePictureAndExit(view);
        });
    });
}

// shownImage returns the view with the image in a window, or nil if it doesn't show one.
static NSView *shownImage(NSString *title) {
    NSView *view = findViews(findWindow(title).contentView, NSClassFromString(@"GQLCanvas")).firstObject;
    return view.hiddenOrHasHiddenAncestor || NSIsEmptyRect(view.frame) ? nil : view;
}

static void checkZoom(NSString *title, SEL action, CGFloat want) {
    NSWindow *window = findWindow(title);
    if (action != NULL && ![NSApp sendAction:action to:window.delegate from:nil]) {
        fail("no action %s\n", sel_getName(action));
    }
    CGFloat got = shownImage(title).enclosingScrollView.magnification;
    if (fabs(got - want) > 0.001) {
        fail("zoom of %s after %s = %g, want %g\n", title.UTF8String, action == NULL ? "opening" : sel_getName(action),
             got, want);
    }
}

void viewFiles(void) {
    NSString *image = @"image.goqltest", *unknown = @"small.goqlunknown", *matched = @"image.goqlunknown";
    inBackground(^{
        waitFor("the image", ^{
            return (BOOL)(shownImage(image) != nil);
        });
        waitFor("the image recognized by its contents", ^{
            return (BOOL)(shownImage(matched) != nil);
        });
        waitFor("the window of a file with an unknown type", ^{
            return (BOOL)(findWindow(unknown) != nil);
        });
        onMain(^{
            if (findWindow(@"GoqlTest") != nil) {
                fail("the window with the settings is open\n");
            }
            if (shownImage(unknown) != nil) {
                fail("shows a file with an unknown type\n");
            }
            for (NSToolbarItem *item in findWindow(unknown).toolbar.items) {
                if ([item.view isKindOfClass:NSPopUpButton.class]) {
                    NSPopUpButton *menu = (NSPopUpButton *)item.view;
                    [menu selectItemAtIndex:[menu indexOfItemWithTitle:@"goql test file"]];
                    [menu sendAction:menu.action to:menu.target];
                }
            }
        });
        waitFor("the file opened as another type", ^{
            return (BOOL)(shownImage(unknown) != nil);
        });
        onMain(^{
            // The images have 512x256 and 64x32 pixels.
            checkZoom(image, NULL, 1);
            checkZoom(unknown, NULL, 10);
            checkZoom(unknown, NSSelectorFromString(@"zoomIn:"), 16);
            checkZoom(unknown, NSSelectorFromString(@"zoomOut:"), 8);
            checkZoom(unknown, NSSelectorFromString(@"zoomToActualSize:"), 1);
            checkZoom(unknown, NSSelectorFromString(@"zoomToFit:"), 10);
            changeFile("background", "black");
            returnToApp();
        });
        waitFor("the new background", ^{
            NSBitmapImageRep *picture = pictureOf(shownImage(image));
            NSColor *color = [picture colorAtX:picture.pixelsWide * 3 / 4 y:picture.pixelsHigh * 3 / 4];
            return (BOOL)(color.alphaComponent == 1 && color.brightnessComponent < 0.01);
        });
        onMain(^{
            writePictureAndExit(findWindow(image).contentView);
        });
    });
}

#pragma clang diagnostic ignored "-Wdeprecated-declarations"

// describe returns what a window shows, or nil if it's not known yet.
static NSString *describe(NSWindow *window) {
    NSView *view = window.contentView;
    WebView *web = findViews(view, WebView.class).firstObject;
    if (web != nil) {
        DOMHTMLImageElement *image = (id)[web.mainFrameDocument querySelector:@"img"];
        return web.loading || image.width == 0
                   ? nil
                   : [NSString stringWithFormat:@"html %@ %d %d", ((DOMHTMLElement *)web.mainFrameDocument.body).innerText,
                                                image.width, image.height];
    }
    PDFView *pdf = findViews(view, PDFView.class).firstObject;
    if (pdf != nil) {
        return [NSString stringWithFormat:@"pdf %d", (int)pdf.document.pageCount];
    }
    if (findViews(view, QLPreviewView.class).count != 0) {
        return @"quicklook";
    }
    NSTextView *text = findViews(view, NSTextView.class).firstObject;
    if (text != nil) {
        BOOL wraps = fabs(text.frame.size.width - text.enclosingScrollView.contentView.bounds.size.width) < 1;
        return [NSString stringWithFormat:@"text %@%s", text.string, wraps ? "" : " with the wrong width"];
    }
    for (NSTextField *field in findViews(view, NSTextField.class)) {
        if (!field.hidden && field.stringValue.length != 0) {
            return [@"message " stringByAppendingString:field.stringValue];
        }
    }
    return nil;
}

// settingControls returns the controls for settings in the window of a file.
static NSArray<NSButton *> *settingControls(NSString *title) {
    NSView *bar = findWindow(title).titlebarAccessoryViewControllers.firstObject.view;
    return bar == nil ? @[] : findViews(bar, NSButton.class);
}

// chooseInWindow changes settings for a single window.
static void chooseInWindow(void) {
    NSString *title = @"settings.goqltest";
    onMain(^{
        if (settingControls(@"text.goqltest").count != 0) {
            fail("has settings that make no difference for the file\n");
        }
        NSArray<NSButton *> *controls = settingControls(title);
        if (controls.count != 2) {
            fail("the window has %d settings instead of 2\n", (int)controls.count);
        }
        NSPopUpButton *palette = (NSPopUpButton *)controls[0];
        [palette selectItemWithTitle:@"Amiga"];
        [palette sendAction:palette.action to:palette.target];
        [controls[1] performClick:nil];
    });
    waitFor("the settings of the window", ^{
        return [describe(findWindow(title)) isEqual:@"text palette Amiga, grid true"];
    });
    // The window keeps its value after the default changes.
    onMain(^{
        changeFile("palette", "gray");
        returnToApp();
    });
    usleep(500000);
    onMain(^{
        NSString *got = describe(findWindow(title));
        if (![got isEqual:@"text palette Amiga, grid true"] ||
            ![((NSPopUpButton *)settingControls(title)[0]).titleOfSelectedItem isEqual:@"Amiga"]) {
            fail("after changing the default, the window shows %s\n", got.UTF8String);
        }
    });
}

void viewDocuments(void) {
    NSDictionary<NSString *, NSString *> *want = @{
        @"text" : @"text plain \u00fcnicode",
        @"rtf" : @"text rich text",
        @"file" : @"text a file",
        @"html" : @"html a page 64 32",
        @"pdf" : @"pdf 1",
        @"settings" : @"text palette VGA, grid false",
        @"audio" : @"quicklook",
        @"audio-picture" : @"quicklook",
        @"audio-file" : @"quicklook",
        @"invalid" : @"message The file can't be shown as \u201cgoql test file\u201d.\n\n"
                     @"the preview is an invalid or unsupported \u201cPDF document\u201d",
        @"panic" : @"message The file can't be shown as \u201cgoql test file\u201d.\n\nquicklook: handler panicked: test",
    };
    inBackground(^{
        for (NSString *name in want) {
            NSString *title = [name stringByAppendingPathExtension:@"goqltest"];
            __block NSString *got;
            waitFor(title.UTF8String, ^{
                got = describe(findWindow(title));
                return (BOOL)(got != nil);
            });
            if (![got isEqual:want[name]]) {
                fail("%s shows %s\n", title.UTF8String, got.UTF8String);
            }
            onMain(^{
                id<NSWindowDelegate> viewer = findWindow(title).delegate;
                [NSApp sendAction:NSSelectorFromString(@"zoomIn:") to:viewer from:nil];
            });
        }
        // Zooming makes the text wrap at another width, and the page larger.
        waitFor("zooming", ^{
            return (BOOL)([describe(findWindow(@"text.goqltest")) isEqual:want[@"text"]] &&
                          [((WebView *)findViews(findWindow(@"html.goqltest").contentView, WebView.class).firstObject)
                                  .mainFrameDocument.documentElement.style.cssText containsString:@"1.25"]);
        });
        chooseInWindow();
        // Every window opens its file again after the settings change, and the page is blank until it has loaded.
        waitFor("the page", ^{
            NSWindow *window = findWindow(@"html.goqltest");
            if ([describe(window) isEqual:want[@"html"]]) {
                writePictureAndExit(window.contentView);
            }
            return NO;
        });
    });
}
