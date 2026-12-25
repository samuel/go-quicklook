// Opens a file in Quick Look's panel, as Finder does, and waits until the window fits an image that's WIDTH
// points wide. It fails if that doesn't happen.
// Usage: panel FILE WIDTH

#import <AppKit/AppKit.h>
#import <Quartz/Quartz.h>

@interface Source : NSObject <QLPreviewPanelDataSource>
@property NSURL *file;
@end

@implementation Source
- (NSInteger)numberOfPreviewItemsInPreviewPanel:(QLPreviewPanel *)panel {
    return 1;
}
- (id<QLPreviewItem>)previewPanel:(QLPreviewPanel *)panel previewItemAtIndex:(NSInteger)index {
    return self.file;
}
@end

// isLoading returns whether Quick Look shows its loading indicator.
static BOOL isLoading(NSView *view) {
    if ([view.className isEqualToString:@"QLLoadingView"]) {
        return YES;
    }
    for (NSView *subview in view.subviews) {
        if (isLoading(subview)) {
            return YES;
        }
    }
    return NO;
}

int main(int argc, char *argv[]) {
    @autoreleasepool {
        if (argc != 3) {
            return 2;
        }
        [NSApplication sharedApplication];
        NSApp.activationPolicy = NSApplicationActivationPolicyAccessory;
        [NSApp finishLaunching];
        Source *source = [Source new];
        source.file = [NSURL fileURLWithPath:@(argv[1])];
        QLPreviewPanel *panel = [QLPreviewPanel sharedPreviewPanel];
        panel.dataSource = source;
        [panel reloadData];
        [panel orderFrontRegardless];

        // The panel opens with a default size and changes it when the preview is ready. It's slightly wider than
        // the image.
        CGFloat width = atof(argv[2]);
        int same = 0;
        for (int i = 0; i < 200 && same < 10; i++) {
            NSDate *next = [NSDate dateWithTimeIntervalSinceNow:0.1];
            NSEvent *event;
            while ((event = [NSApp nextEventMatchingMask:NSEventMaskAny
                                               untilDate:next
                                                  inMode:NSDefaultRunLoopMode
                                                 dequeue:YES]) != nil) {
                [NSApp sendEvent:event];
            }
            CGFloat got = panel.frame.size.width;
            same = got >= width && got <= width + 40 ? same + 1 : 0;
        }
        if (same < 10) {
            fprintf(stderr, "the window is %s%s\n", NSStringFromSize(panel.frame.size).UTF8String,
                    isLoading(panel.contentView) ? " with a QLLoadingView" : "");
            return 1;
        }
    }
}
