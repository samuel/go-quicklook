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

static NSString *takeString(char *s) {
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

// title returns a value to show in a menu. A value that's all lowercase starts with a capital letter.
static NSString *title(NSString *value) {
    if (value.length == 0 || ![value isEqualToString:value.lowercaseString]) {
        return value;
    }
    NSRange first = [value rangeOfComposedCharacterSequenceAtIndex:0];
    return [value stringByReplacingCharactersInRange:first withString:[value substringWithRange:first].uppercaseString];
}

// GQLSettings has the controls for the app's settings. Each one is a dictionary with the fields of AppSetting.
@interface GQLSettings : NSObject
@property NSArray<NSMutableDictionary *> *settings;
@property NSMutableArray<NSButton *> *buttons; // one for each setting
@end

@implementation GQLSettings
- (instancetype)init {
    if ((self = [super init])) {
        _buttons = [NSMutableArray array];
        [self load];
        // goql can change the settings while the user is in another app.
        [NSNotificationCenter.defaultCenter addObserver:self
                                               selector:@selector(load)
                                                   name:NSApplicationDidBecomeActiveNotification
                                                 object:nil];
    }
    return self;
}
// load reads the current values and shows them in the controls.
- (void)load {
    NSData *json = [takeString(gqlSettings()) dataUsingEncoding:NSUTF8StringEncoding];
    self.settings = [NSJSONSerialization JSONObjectWithData:json options:NSJSONReadingMutableContainers error:NULL];
    for (NSButton *button in self.buttons) {
        [self show:self.settings[button.tag] in:button];
    }
}
- (NSView *)view {
    NSGridView *grid = [NSGridView gridViewWithNumberOfColumns:2 rows:0];
    grid.rowAlignment = NSGridRowAlignmentFirstBaseline;
    [self.settings enumerateObjectsUsingBlock:^(NSDictionary *setting, NSUInteger i, BOOL *stop) {
        NSButton *button;
        NSView *label = NSGridCell.emptyContentView;
        if ([setting[@"switch"] boolValue]) {
            button = [NSButton checkboxWithTitle:setting[@"description"] target:self action:@selector(change:)];
        } else {
            NSPopUpButton *popUp = [NSPopUpButton new];
            for (NSString *value in setting[@"values"]) {
                // The menu allows equal titles, unlike the methods of the button.
                [popUp.menu addItemWithTitle:title(value) action:NULL keyEquivalent:@""].representedObject = value;
            }
            popUp.target = self;
            popUp.action = @selector(change:);
            popUp.accessibilityLabel = setting[@"description"];
            button = popUp;
            label = [NSTextField labelWithString:[setting[@"description"] stringByAppendingString:@":"]];
        }
        button.tag = i;
        [self.buttons addObject:button];
        [self show:setting in:button];
        [grid addRowWithViews:@[ label, button ]];
    }];
    // Without labels, the empty column would indent the checkboxes.
    [grid columnAtIndex:0].hidden =
        [self.settings filteredArrayUsingPredicate:[NSPredicate predicateWithFormat:@"switch == NO"]].count == 0;
    NSTextField *note = [NSTextField labelWithString:@"Changes apply to the next preview."];
    note.font = [NSFont systemFontOfSize:NSFont.smallSystemFontSize];
    note.textColor = NSColor.secondaryLabelColor;
    NSStackView *stack = [NSStackView stackViewWithViews:@[ grid, note ]];
    stack.orientation = NSUserInterfaceLayoutOrientationVertical;
    stack.alignment = NSLayoutAttributeLeading;
    stack.frame = (NSRect){NSZeroPoint, stack.fittingSize};
    // NSAlert only aligns a view with its text if the view has no constraints of its own.
    NSView *view = [[NSView alloc] initWithFrame:stack.frame];
    [view addSubview:stack];
    return view;
}
- (void)show:(NSDictionary *)setting in:(NSButton *)button {
    if ([button isKindOfClass:NSPopUpButton.class]) {
        [(NSPopUpButton *)button selectItemAtIndex:[setting[@"values"] indexOfObject:setting[@"value"]]];
    } else {
        button.state = [setting[@"value"] isEqual:@"on"] ? NSControlStateValueOn : NSControlStateValueOff;
    }
}
- (void)change:(NSButton *)button {
    NSMutableDictionary *setting = self.settings[button.tag];
    NSString *value = [button isKindOfClass:NSPopUpButton.class]
                          ? ((NSPopUpButton *)button).selectedItem.representedObject
                          : (button.state == NSControlStateValueOn ? @"on" : @"off");
    NSString *error = takeString(gqlChangeSetting((char *)[setting[@"name"] UTF8String], (char *)value.UTF8String));
    if (error == nil) {
        setting[@"value"] = value;
        return;
    }
    [self show:setting in:button];
    NSAlert *alert = [NSAlert new];
    alert.messageText = @"The setting couldn't be saved";
    alert.informativeText = error;
    [alert runModal];
}
@end

void gqlShowApp(void) {
    @autoreleasepool {
        NSBundle *bundle = NSBundle.mainBundle;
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
        // The controls don't keep a reference to it.
        NS_VALID_UNTIL_END_OF_SCOPE GQLSettings *controls = [GQLSettings new];
        if (controls.settings.count != 0) {
            alert.accessoryView = [controls view];
        }
        [alert addButtonWithTitle:@"Done"];
        [alert addButtonWithTitle:@"Open System Settings"];
        [NSApp activateIgnoringOtherApps:YES];
        if ([alert runModal] == NSAlertSecondButtonReturn) {
            [NSWorkspace.sharedWorkspace
                openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.LoginItems-Settings.extension"]];
        }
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
