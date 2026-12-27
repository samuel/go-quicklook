#import <AppKit/AppKit.h>

#import "_cgo_export.h"

// addControls adds the buttons in the grid with the settings.
static void addControls(NSView *view, NSMutableArray<NSButton *> *controls) {
    for (NSView *subview in view.subviews) {
        if ([view isKindOfClass:NSGridView.class] && [subview isKindOfClass:NSButton.class]) {
            [controls addObject:(NSButton *)subview];
        }
        addControls(subview, controls);
    }
}

void chooseSetting(const char *value) {
    NSTimer *timer = [NSTimer timerWithTimeInterval:0.5
                                            repeats:YES
                                              block:^(NSTimer *t) {
        if (!NSApp.modalWindow.visible) {
            return;
        }
        [t invalidate];
        NSView *view = NSApp.modalWindow.contentView;
        NSMutableArray<NSButton *> *controls = [NSMutableArray array];
        addControls(view, controls);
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
            printf("changed %d of %d controls instead of 2\n", changed, (int)controls.count);
            exit(1);
        }

        changeFile("palette", "gray");
        [NSNotificationCenter.defaultCenter postNotificationName:NSApplicationDidBecomeActiveNotification object:NSApp];
        NSMutableArray<NSString *> *shown = [NSMutableArray array];
        for (NSButton *control in controls) {
            [shown addObject:[control isKindOfClass:NSPopUpButton.class] ? ((NSPopUpButton *)control).titleOfSelectedItem
                                                                         : @(control.state).stringValue];
        }
        NSString *got = [shown componentsJoinedByString:@" "];
        if (![got isEqualToString:@"Gray 1 Off Black"]) {
            printf("after changing the file, the window shows: %s\n", got.UTF8String);
            exit(1);
        }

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
        // The window only closes after an event when it's stopped from a timer.
        [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                            location:NSZeroPoint
                                       modifierFlags:0
                                           timestamp:0
                                        windowNumber:0
                                             context:nil
                                             subtype:0
                                               data1:0
                                               data2:0]
                 atStart:YES];
    }];
    [NSRunLoop.mainRunLoop addTimer:timer forMode:NSRunLoopCommonModes];
}
