//go:build darwin && cgo

#import <CoreGraphics/CoreGraphics.h>
#import <Foundation/Foundation.h>
#import <QuickLookThumbnailing/QuickLookThumbnailing.h>
#import <QuickLookUI/QuickLookUI.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#include <crt_externs.h>
#include <os/log.h>
#import "objc_darwin.h"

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
        NSArray *lines = [@[ point, NSBundle.mainBundle.bundleIdentifier ?: @"" ]
            arrayByAddingObjectsFromArray:supportedTypes()];
        return strdup([lines componentsJoinedByString:@"\n"].UTF8String);
    }
}

char *gqlTempDir(void) {
    @autoreleasepool {
        return strdup(NSTemporaryDirectory().fileSystemRepresentation);
    }
}

gql_bytes gqlSRGBProfile(void) {
    CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    NSData *profile = CFBridgingRelease(CGColorSpaceCopyICCData(space));
    CGColorSpaceRelease(space);
    void *data = malloc(profile.length);
    memcpy(data, profile.bytes, profile.length);
    return (gql_bytes){data, profile.length};
}

NSString *takeString(char *s) {
    if (s == NULL) {
        return nil;
    }
    NSString *str = @(s);
    free(s);
    return str;
}

char *gqlAppID(void) {
    @autoreleasepool {
        NSBundle *bundle = NSBundle.mainBundle;
        BOOL isApp = [bundle.infoDictionary[@"CFBundlePackageType"] isEqual:@"APPL"];
        return strdup(isApp && bundle.bundleIdentifier != nil ? bundle.bundleIdentifier.UTF8String : "");
    }
}

char *gqlFileType(const char *path, char **error) {
    @autoreleasepool {
        NSString *type;
        NSError *failure;
        // Unlike mdls, this also works when Spotlight is off.
        if (![[NSURL fileURLWithPath:@(path)] getResourceValue:&type forKey:NSURLTypeIdentifierKey error:&failure] ||
            type == nil) {
            *error = strdup((failure.localizedDescription ?: @"the file has no type").UTF8String);
            return NULL;
        }
        return strdup(type.UTF8String);
    }
}

char *gqlTypeInfo(const char *identifier) {
    @autoreleasepool {
        UTType *type = [UTType typeWithIdentifier:@(identifier)];
        if (type == nil) {
            return NULL;
        }
        NSMutableArray<NSString *> *supertypes = [NSMutableArray new];
        for (UTType *supertype in type.supertypes) {
            [supertypes addObject:supertype.identifier];
        }
        NSDictionary *info = @{
            @"Description" : type.localizedDescription ?: @"",
            @"Extensions" : type.tags[UTTagClassFilenameExtension] ?: @[],
            @"Supertypes" : supertypes,
        };
        NSData *json = [NSJSONSerialization dataWithJSONObject:info options:0 error:NULL];
        return strndup(json.bytes, json.length);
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

id makeImage(gql_image m, GQLMemory *memory) {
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

NSString *contentTypeOf(NSURL *url, NSArray<NSString *> *supportedTypes) {
    UTType *type = nil;
    [url getResourceValue:&type forKey:NSURLContentTypeKey error:NULL];
    if (type == nil) {
        type = [UTType typeWithFilenameExtension:url.pathExtension];
    }
    if ([supportedTypes containsObject:type.identifier]) {
        return type.identifier;
    }
    for (NSString *identifier in supportedTypes) {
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
    if (path != nil) {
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
        gql_reply r = gqlPreview((char *)contentTypeOf(url, supportedTypes()).UTF8String, (char *)url.fileSystemRepresentation);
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
        gql_reply r = gqlThumbnail((char *)contentTypeOf(url, supportedTypes()).UTF8String, (char *)url.fileSystemRepresentation,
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
