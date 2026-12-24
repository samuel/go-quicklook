// Writes the thumbnail of a file from Quick Look as rows of RGBA pixels, and prints its size.
// Usage: thumbnail FILE SIZE OUTPUT

#import <AppKit/AppKit.h>
#import <QuickLookThumbnailing/QuickLookThumbnailing.h>

int main(int argc, char *argv[]) {
    @autoreleasepool {
        if (argc != 4) {
            return 2;
        }
        CGFloat size = atof(argv[2]);
        QLThumbnailGenerationRequest *request = [[QLThumbnailGenerationRequest alloc]
              initWithFileAtURL:[NSURL fileURLWithPath:@(argv[1])]
                           size:CGSizeMake(size, size)
                          scale:2
            representationTypes:QLThumbnailGenerationRequestRepresentationTypeThumbnail];
        dispatch_semaphore_t done = dispatch_semaphore_create(0);
        __block int status = 1;
        [QLThumbnailGenerator.sharedGenerator
            generateBestRepresentationForRequest:request
                               completionHandler:^(QLThumbnailRepresentation *thumbnail, NSError *error) {
                                   if (thumbnail == nil) {
                                       fprintf(stderr, "%s\n", error.description.UTF8String);
                                   } else {
                                       CGImageRef image = thumbnail.CGImage;
                                       size_t width = CGImageGetWidth(image), height = CGImageGetHeight(image);
                                       NSMutableData *pixels = [NSMutableData dataWithLength:width * height * 4];
                                       CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
                                       CGContextRef ctx =
                                           CGBitmapContextCreate(pixels.mutableBytes, width, height, 8, width * 4,
                                                                 space, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
                                       CGContextDrawImage(ctx, CGRectMake(0, 0, width, height), image);
                                       CGContextRelease(ctx);
                                       CGColorSpaceRelease(space);
                                       if ([pixels writeToFile:@(argv[3]) atomically:NO]) {
                                           printf("%zu %zu\n", width, height);
                                           status = 0;
                                       }
                                   }
                                   dispatch_semaphore_signal(done);
                               }];
        if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 60 * NSEC_PER_SEC)) != 0) {
            fprintf(stderr, "timed out\n");
        }
        return status;
    }
}
