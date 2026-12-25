// Opens a file in Quick Look's panel, as Finder does, and prints the width and height of the window that Quick
// Look chooses for it.
// Usage: panel FILE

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

int main(int argc, char *argv[]) {
    @autoreleasepool {
        if (argc != 2) {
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

        // The panel opens with a default size and changes it when the preview is ready.
        NSSize size = NSZeroSize;
        NSDate *start = [NSDate date], *changed = start;
        while (-start.timeIntervalSinceNow < 30 &&
               (-start.timeIntervalSinceNow < 5 || -changed.timeIntervalSinceNow < 3)) {
            NSEvent *event = [NSApp nextEventMatchingMask:NSEventMaskAny
                                                untilDate:[NSDate dateWithTimeIntervalSinceNow:0.1]
                                                   inMode:NSDefaultRunLoopMode
                                                  dequeue:YES];
            if (event != nil) {
                [NSApp sendEvent:event];
            }
            if (!NSEqualSizes(panel.frame.size, size)) {
                size = panel.frame.size;
                changed = [NSDate date];
            }
        }
        printf("%.0fx%.0f\n", size.width, size.height);
    }
}
