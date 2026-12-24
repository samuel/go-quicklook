//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <Foundation/Foundation.h>
#import <QuickLookThumbnailing/QuickLookThumbnailing.h>
#import <QuickLookUI/QuickLookUI.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#include <crt_externs.h>
#include <os/log.h>
#include "_cgo_export.h"

extern int NSExtensionMain(int argc, char *argv[]);

static NSDictionary *extensionInfo(void) {
    return NSBundle.mainBundle.infoDictionary[@"NSExtension"];
}

static NSArray<NSString *> *supportedTypes(void) {
    return extensionInfo()[@"NSExtensionAttributes"][@"QLSupportedContentTypes"] ?: @[];
}

char *gqlExtensionInfo(void) {
    @autoreleasepool {
        NSString *point = extensionInfo()[@"NSExtensionPointIdentifier"];
        if (point == nil) {
            return NULL;
        }
        NSArray *lines = [@[ point ] arrayByAddingObjectsFromArray:supportedTypes()];
        return strdup([lines componentsJoinedByString:@"\n"].UTF8String);
    }
}

char *gqlTempDir(void) {
    @autoreleasepool {
        return strdup(NSTemporaryDirectory().fileSystemRepresentation);
    }
}

int gqlShowApp(void) {
    @autoreleasepool {
        NSBundle *bundle = NSBundle.mainBundle;
        if (![bundle.infoDictionary[@"CFBundlePackageType"] isEqual:@"APPL"]) {
            return 0;
        }
        NSMutableOrderedSet<NSString *> *types = [NSMutableOrderedSet orderedSet];
        for (NSURL *url in [NSFileManager.defaultManager contentsOfDirectoryAtURL:bundle.builtInPlugInsURL
                                                       includingPropertiesForKeys:nil
                                                                          options:0
                                                                            error:NULL]) {
            NSDictionary *extension = [NSBundle bundleWithURL:url].infoDictionary[@"NSExtension"];
            for (NSString *identifier in extension[@"NSExtensionAttributes"][@"QLSupportedContentTypes"]) {
                [types addObject:[UTType typeWithIdentifier:identifier].localizedDescription ?: identifier];
            }
        }

        [NSApplication.sharedApplication setActivationPolicy:NSApplicationActivationPolicyRegular];
        NSAlert *alert = [NSAlert new];
        alert.messageText = bundle.infoDictionary[@"CFBundleName"] ?: @"Quick Look";
        alert.informativeText = [NSString
            stringWithFormat:@"This app adds Quick Look support to Finder for:\n\n%@\n\nKeep the app installed to use it. "
                             @"If files don't show a preview, check that Quick Look is turned on for the app in "
                             @"System Settings > General > Login Items & Extensions.",
                             [types.array componentsJoinedByString:@"\n"]];
        [alert addButtonWithTitle:@"Done"];
        [alert addButtonWithTitle:@"Open System Settings"];
        [NSApp activateIgnoringOtherApps:YES];
        if ([alert runModal] == NSAlertSecondButtonReturn) {
            [NSWorkspace.sharedWorkspace
                openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.LoginItems-Settings.extension"]];
        }
        return 1;
    }
}

int gqlRun(void) {
    return NSExtensionMain(*_NSGetArgc(), *_NSGetArgv());
}

void gqlLog(const char *message, size_t len) {
    static os_log_t log;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        log = os_log_create(NSBundle.mainBundle.bundleIdentifier.UTF8String ?: "quicklook", "go");
    });
    os_log(log, "%{public}.*s", (int)len, message);
}

// GQLMemory releases the memory of a reply when the last object that uses it is deallocated.
@interface GQLMemory : NSObject
@property(readonly) uintptr_t handle;
@end

@implementation GQLMemory
- (instancetype)initWithHandle:(uintptr_t)handle {
    if ((self = [super init])) {
        _handle = handle;
    }
    return self;
}
- (void)dealloc {
    gqlRelease(_handle);
}
@end

static NSString *takeString(char *s) {
    if (s == NULL) {
        return nil;
    }
    NSString *str = @(s);
    free(s);
    return str;
}

static NSError *makeError(NSString *message) {
    return [NSError errorWithDomain:@"quicklook"
                               code:1
                           userInfo:@{NSLocalizedDescriptionKey : message ?: @"unknown error"}];
}

static NSData *makeData(gql_bytes b, GQLMemory *memory) {
    if (b.len == 0) {
        return [NSData data];
    }
    return [[NSData alloc] initWithBytesNoCopy:(void *)b.data
                                        length:b.len
                                   deallocator:^(void *bytes, NSUInteger length) {
                                       (void)memory; // retained until the data is deallocated
                                   }];
}

// makeImage returns a CGImage.
static id makeImage(gql_image m, GQLMemory *memory) {
    CGDataProviderRef provider =
        CGDataProviderCreateWithCFData((__bridge CFDataRef)makeData(m.pix, memory));
    CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    CGBitmapInfo info =
        (CGBitmapInfo)(m.premultiplied ? kCGImageAlphaPremultipliedLast : kCGImageAlphaLast);
    CGImageRef image = CGImageCreate(m.width, m.height, 8, 32, m.stride, space, info, provider, NULL,
                                     true, kCGRenderingIntentDefault);
    CGColorSpaceRelease(space);
    CGDataProviderRelease(provider);
    return CFBridgingRelease(image);
}

// contentTypeOf returns the supported type that the file matches.
static NSString *contentTypeOf(NSURL *url) {
    UTType *type = nil;
    [url getResourceValue:&type forKey:NSURLContentTypeKey error:NULL];
    if (type == nil) {
        type = [UTType typeWithFilenameExtension:url.pathExtension];
    }
    if ([supportedTypes() containsObject:type.identifier]) {
        return type.identifier;
    }
    for (NSString *identifier in supportedTypes()) {
        UTType *supported = [UTType typeWithIdentifier:identifier];
        if (supported != nil && [type conformsToType:supported]) {
            return identifier;
        }
    }
    return type.identifier ?: @"";
}

static QLPreviewReply *makePreview(gql_reply r) {
    GQLMemory *memory = [[GQLMemory alloc] initWithHandle:r.handle];
    NSString *title = takeString(r.title);
    NSString *path = takeString(r.path);
    NSString *contentType = takeString(r.content_type);
    NSMutableDictionary *attachments = [NSMutableDictionary dictionary];
    for (int i = 0; i < r.attachment_count; i++) {
        gql_attachment a = r.attachments[i];
        NSString *identifier = takeString(a.identifier);
        UTType *type = [UTType typeWithIdentifier:takeString(a.content_type)];
        if (identifier != nil && type != nil) {
            attachments[identifier] =
                [[QLPreviewReplyAttachment alloc] initWithData:makeData(a.data, memory)
                                                   contentType:type];
        }
    }
    free(r.attachments);

    QLPreviewReply *reply = nil;
    if (r.image.pix.data != NULL) {
        id image = makeImage(r.image, memory);
        CGSize size = CGSizeMake(r.image.width, r.image.height);
        if (image != nil) {
            reply = [[QLPreviewReply alloc]
                initWithContextSize:size
                           isBitmap:YES
                       drawingBlock:^BOOL(CGContextRef ctx, QLPreviewReply *reply, NSError **error) {
                           CGContextDrawImage(ctx, CGRectMake(0, 0, size.width, size.height),
                                              (__bridge CGImageRef)image);
                           const uint8_t *d = CGBitmapContextGetData(ctx);
                           CGColorSpaceRef cs = CGBitmapContextGetColorSpace(ctx);
                           NSLog(@"GQLPROBE %{public}s bpc=%zu info=%x first=%d,%d,%d,%d", [(__bridge NSString *)CGColorSpaceGetName(cs) UTF8String] ?: "unnamed", CGBitmapContextGetBitsPerComponent(ctx),
                               CGBitmapContextGetBitmapInfo(ctx), d?d[0]:-1, d?d[1]:-1, d?d[2]:-1, d?d[3]:-1);
                           return YES;
                       }];
        }
    } else if (path != nil) {
        reply = [[QLPreviewReply alloc] initWithFileURL:[NSURL fileURLWithPath:path]];
    } else {
        UTType *type = [UTType typeWithIdentifier:contentType];
        NSData *data = makeData(r.data, memory);
        if (type != nil) {
            reply = [[QLPreviewReply alloc]
                initWithDataOfContentType:type
                              contentSize:CGSizeMake(r.width, r.height)
                        dataCreationBlock:^NSData *(QLPreviewReply *reply, NSError **error) {
                            return data;
                        }];
            reply.stringEncoding = NSUTF8StringEncoding;
            reply.attachments = attachments;
        }
    }
    if (title.length != 0) {
        reply.title = title;
    }
    return reply;
}

@interface GQLPreviewProvider : QLPreviewProvider <QLPreviewingController>
@end

@implementation GQLPreviewProvider
- (void)providePreviewForFileRequest:(QLFilePreviewRequest *)request
                   completionHandler:(void (^)(QLPreviewReply *, NSError *))handler {
    NSURL *url = request.fileURL;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        gql_reply r = gqlPreview((char *)contentTypeOf(url).UTF8String, (char *)url.fileSystemRepresentation);
        if (r.error != NULL) {
            handler(nil, makeError(takeString(r.error)));
            return;
        }
        QLPreviewReply *reply = makePreview(r);
        handler(reply, reply == nil ? makeError(@"invalid preview") : nil);
    });
}
@end

@interface GQLThumbnailProvider : QLThumbnailProvider
@end

@implementation GQLThumbnailProvider
- (void)provideThumbnailForFileRequest:(QLFileThumbnailRequest *)request
                     completionHandler:(void (^)(QLThumbnailReply *, NSError *))handler {
    NSURL *url = request.fileURL;
    CGSize max = request.maximumSize;
    CGFloat backing = request.scale;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        gql_reply r = gqlThumbnail((char *)contentTypeOf(url).UTF8String, (char *)url.fileSystemRepresentation,
                                   (int)ceil(max.width * backing), (int)ceil(max.height * backing));
        if (r.error != NULL) {
            handler(nil, makeError(takeString(r.error)));
            return;
        }
        id image = makeImage(r.image, [[GQLMemory alloc] initWithHandle:r.handle]);
        if (image == nil) {
            handler(nil, makeError(@"invalid thumbnail"));
            return;
        }
        double scale = MIN(max.width / r.image.width, max.height / r.image.height);
        CGSize size = CGSizeMake(MAX(1, floor(r.image.width * scale)), MAX(1, floor(r.image.height * scale)));
        // The context is in pixels but the reply size is in points.
        CGRect rect = CGRectMake(0, 0, size.width * backing, size.height * backing);
        // Enlarged pixel art stays sharp without interpolation.
        CGInterpolationQuality quality =
            rect.size.width > r.image.width ? kCGInterpolationNone : kCGInterpolationHigh;
        handler([QLThumbnailReply replyWithContextSize:size
                                          drawingBlock:^BOOL(CGContextRef ctx) {
                                              CGContextSetInterpolationQuality(ctx, quality);
                                              CGContextDrawImage(ctx, rect, (__bridge CGImageRef)image);
                                              return YES;
                                          }],
                nil);
    });
}
@end
