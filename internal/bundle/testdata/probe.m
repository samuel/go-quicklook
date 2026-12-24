#define main tool_main
#include "preview.m"
#undef main
static void px(NSString *n, NSBitmapImageRep *r) {
    printf("%s: %s", n.UTF8String, r.colorSpace.description.UTF8String);
    for (int i = 0; i < 3; i++) {
        NSUInteger p[5] = {0};
        [r getPixel:p atX:r.pixelsWide * (i == 1 ? 3 : 1) / 4 y:r.pixelsHigh * (i == 2 ? 7 : 5) / 12];
        printf(" (%lu %lu %lu %lu)", p[0], p[1], p[2], p[3]);
    }
    printf("\n");
}
static void both(NSString *n, NSWindow *w) {
    CGImageRef (*f)(CGRect, uint32_t, uint32_t, uint32_t) = dlsym(RTLD_DEFAULT, "CGWindowListCreateImage");
    CGImageRef i = f(CGRectNull, 8, (uint32_t)w.windowNumber, 1);
    px([n stringByAppendingString:@" raw"], [[NSBitmapImageRep alloc] initWithCGImage:i]);
    px([n stringByAppendingString:@" sRGB"], capture(w));
}
int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        NSApp.activationPolicy = NSApplicationActivationPolicyAccessory;
        printf("screen: %s\n", NSScreen.mainScreen.colorSpace.description.UTF8String);
        CGColorSpaceRef s = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
        CGContextRef c = CGBitmapContextCreate(NULL, 400, 300, 8, 0, s, kCGImageAlphaPremultipliedLast);
        CGFloat q[4][7] = {{1,1,1,0,0,400,300},{200/255.,0,0,0,150,200,100},{0,150/255.,0,200,150,200,100},{0,0,100/255.,0,50,200,100}};
        for (int i = 0; i < 4; i++) {
            CGFloat k[4] = {q[i][0], q[i][1], q[i][2], 1};
            CGColorRef col = CGColorCreate(s, k);
            CGContextSetFillColorWithColor(c, col);
            CGContextFillRect(c, CGRectMake(q[i][3], q[i][4], q[i][5], q[i][6]));
        }
        CGImageRef im = CGBitmapContextCreateImage(c);
        NSString *path = [NSTemporaryDirectory() stringByAppendingPathComponent:NSUUID.UUID.UUIDString];
        path = [path stringByAppendingString:@".png"];
        [[[[NSBitmapImageRep alloc] initWithCGImage:im] representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:path atomically:YES];
        NSRect fr = NSMakeRect(0, 0, 400, 300);
        for (int i = 0; i < 2; i++) {
            NSWindow *w = [[NSWindow alloc] initWithContentRect:fr styleMask:0 backing:NSBackingStoreBuffered defer:NO];
            w.releasedWhenClosed = NO;
            if (i == 0) {
                NSImageView *v = [NSImageView imageViewWithImage:[[NSImage alloc] initWithCGImage:im size:fr.size]];
                w.contentView = v;
            } else {
                QLPreviewView *v = [[QLPreviewView alloc] initWithFrame:fr style:QLPreviewViewStyleNormal];
                w.contentView = v;
                v.previewItem = [NSURL fileURLWithPath:path];
            }
            [w orderFrontRegardless];
            runFor(4);
            both(i == 0 ? @"own window" : @"Quick Look PNG", w);
            [w close];
        }
    }
}
