#import <AppKit/AppKit.h>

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
    NSString *image = @"image.goqltest", *unknown = @"small.goqlunknown";
    inBackground(^{
        waitFor("the image", ^{
            return (BOOL)(shownImage(image) != nil);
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
