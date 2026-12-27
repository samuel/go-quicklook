#import <AppKit/AppKit.h>

static NSPopUpButton *findPopUp(NSView *view) {
    if ([view isKindOfClass:NSPopUpButton.class]) {
        return (NSPopUpButton *)view;
    }
    for (NSView *subview in view.subviews) {
        NSPopUpButton *found = findPopUp(subview);
        if (found != nil) {
            return found;
        }
    }
    return nil;
}

void chooseSetting(const char *value) {
    NSTimer *timer = [NSTimer timerWithTimeInterval:1
                                            repeats:NO
                                              block:^(NSTimer *t) {
        NSView *view = NSApp.modalWindow.contentView;
        NSPopUpButton *button = findPopUp(view);
        NSInteger item = [button indexOfItemWithRepresentedObject:@(value)];
        if (button == nil || item < 0) {
            printf("the window has no control with the value\n");
            exit(1);
        }
        [button selectItemAtIndex:item];
        [button sendAction:button.action to:button.target];

        NSBitmapImageRep *picture = [view bitmapImageRepForCachingDisplayInRect:view.bounds];
        [NSGraphicsContext saveGraphicsState];
        NSGraphicsContext.currentContext = [NSGraphicsContext graphicsContextWithBitmapImageRep:picture];
        [view.effectiveAppearance performAsCurrentDrawingAppearance:^{
            [NSColor.windowBackgroundColor setFill];
            NSRectFill(view.bounds);
        }];
        [NSGraphicsContext restoreGraphicsState];
        [view cacheDisplayInRect:view.bounds toBitmapImageRep:picture];
        NSData *png = [picture representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
        fwrite(png.bytes, 1, png.length, stdout);
        fflush(stdout);
        [NSApp stopModal];
    }];
    [NSRunLoop.mainRunLoop addTimer:timer forMode:NSRunLoopCommonModes];
}
