//go:build darwin && cgo

#import "content_darwin.h"
#import <PDFKit/PDFKit.h>
#import <QuickLookUI/QuickLookUI.h>
#import <WebKit/WebKit.h>

const CGFloat minZoom = 1.0 / 64, maxZoom = 64;

// fitZoom returns the zoom at which an image fits. Enlarged pixels all have the same size.
static CGFloat fitZoom(NSSize image, NSSize available) {
    CGFloat zoom = MIN(available.width / image.width, available.height / image.height);
    return MIN(MAX(zoom > 1 ? floor(zoom) : zoom, minZoom), maxZoom);
}

@implementation GQLContent
- (NSView *)view {
    return nil;
}
- (BOOL)zooms {
    return YES;
}
- (CGFloat)zoomStep {
    return 1.25;
}
- (CGFloat)zoomToFit {
    return 1;
}
- (NSSize)windowSizeFor:(NSSize)available {
    NSSize size = self.size.width > 0 && self.size.height > 0 ? self.size : NSMakeSize(700, 800);
    return NSMakeSize(MIN(size.width, available.width), MIN(size.height, available.height));
}
- (NSPoint)scrollPosition {
    return NSZeroPoint;
}
- (void)setScrollPosition:(NSPoint)position {
}
@end

// GQLCanvas draws an image, with sharp edges when it's enlarged. Its size is one point for each pixel.
@interface GQLCanvas : NSView
@property id image; // a CGImage
@end

@implementation GQLCanvas
- (instancetype)initWithImage:(id)image {
    CGImageRef m = (__bridge CGImageRef)image;
    if ((self = [super initWithFrame:NSMakeRect(0, 0, CGImageGetWidth(m), CGImageGetHeight(m))])) {
        _image = image;
    }
    return self;
}
- (void)drawRect:(NSRect)dirty {
    CGContextRef ctx = NSGraphicsContext.currentContext.CGContext;
    // The transform includes the zoom and the scale of the display.
    BOOL enlarged = fabs(CGContextGetCTM(ctx).a) >= 1;
    CGContextSetInterpolationQuality(ctx, enlarged ? kCGInterpolationNone : kCGInterpolationHigh);
    CGContextDrawImage(ctx, self.bounds, (__bridge CGImageRef)self.image);
}
@end

// GQLCenteringClipView centers a document that's smaller than the window.
@interface GQLCenteringClipView : NSClipView
@end

@implementation GQLCenteringClipView
- (NSRect)constrainBoundsRect:(NSRect)proposed {
    NSRect rect = [super constrainBoundsRect:proposed];
    NSSize size = self.documentView.frame.size;
    if (rect.size.width > size.width) {
        rect.origin.x = (size.width - rect.size.width) / 2;
    }
    if (rect.size.height > size.height) {
        rect.origin.y = (size.height - rect.size.height) / 2;
    }
    return rect;
}
@end

// GQLScrollContent is content in a scroll view.
@interface GQLScrollContent : GQLContent
@property NSScrollView *scrollView;
@end

@implementation GQLScrollContent
- (instancetype)initWithDocument:(NSView *)document clipView:(NSClipView *)clipView {
    if ((self = [super init])) {
        _scrollView = [NSScrollView new];
        _scrollView.contentView = clipView;
        _scrollView.drawsBackground = NO;
        _scrollView.hasVerticalScroller = YES;
        _scrollView.hasHorizontalScroller = YES;
        _scrollView.autohidesScrollers = YES; // otherwise they can cover the edge of an image that fits
        _scrollView.allowsMagnification = YES;
        _scrollView.minMagnification = minZoom;
        _scrollView.maxMagnification = maxZoom;
        _scrollView.documentView = document;
        self.size = document.frame.size;
        [NSNotificationCenter.defaultCenter addObserver:self
                                               selector:@selector(willMagnify:)
                                                   name:NSScrollViewWillStartLiveMagnifyNotification
                                                 object:_scrollView];
    }
    return self;
}
- (void)willMagnify:(NSNotification *)notification {
    self.onMagnify();
}
- (NSView *)view {
    return self.scrollView;
}
- (CGFloat)zoom {
    return self.scrollView.magnification;
}
- (void)setZoom:(CGFloat)zoom {
    self.scrollView.magnification = zoom;
}
- (NSPoint)scrollPosition {
    return self.scrollView.contentView.bounds.origin;
}
- (void)setScrollPosition:(NSPoint)position {
    [self.scrollView.contentView scrollToPoint:position];
    [self.scrollView reflectScrolledClipView:self.scrollView.contentView];
}
@end

@interface GQLImageContent : GQLScrollContent
@end

@implementation GQLImageContent
- (instancetype)initWithImage:(id)image {
    return [super initWithDocument:[[GQLCanvas alloc] initWithImage:image] clipView:[GQLCenteringClipView new]];
}
// With powers of two, all enlarged pixels have the same size.
- (CGFloat)zoomStep {
    return 2;
}
- (CGFloat)zoomToFit {
    return fitZoom(self.size, self.scrollView.frame.size);
}
// Small images are enlarged.
- (NSSize)windowSizeFor:(NSSize)available {
    CGFloat zoom = 1;
    if (self.size.width > available.width || self.size.height > available.height) {
        zoom = fitZoom(self.size, available);
    } else if (self.size.width < 640 && self.size.height < 480) {
        zoom = fitZoom(self.size, NSMakeSize(640, 480));
    }
    return NSMakeSize(ceil(self.size.width * zoom), ceil(self.size.height * zoom));
}
@end

@interface GQLTextContent : GQLScrollContent
@end

@implementation GQLTextContent
- (instancetype)initWithText:(NSAttributedString *)text {
    NSTextView *view = [NSTextView new];
    view.editable = NO;
    view.drawsBackground = NO;
    view.textContainerInset = NSMakeSize(8, 8);
    view.verticallyResizable = YES;
    view.maxSize = NSMakeSize(CGFLOAT_MAX, CGFLOAT_MAX);
    [view.textStorage setAttributedString:text];
    if ((self = [super initWithDocument:view clipView:[NSClipView new]])) {
        self.size = NSZeroSize;
        self.scrollView.hasHorizontalScroller = NO;
        // The lines wrap at the edge of the window. The bounds also change with the zoom.
        self.scrollView.contentView.postsBoundsChangedNotifications = YES;
        for (NSNotificationName name in @[ NSViewBoundsDidChangeNotification, NSViewFrameDidChangeNotification ]) {
            [NSNotificationCenter.defaultCenter addObserver:self
                                                   selector:@selector(fitWidth:)
                                                       name:name
                                                     object:self.scrollView.contentView];
        }
    }
    return self;
}
- (void)fitWidth:(NSNotification *)notification {
    NSView *document = self.scrollView.documentView;
    CGFloat width = self.scrollView.contentView.bounds.size.width;
    if (fabs(document.frame.size.width - width) > 0.5) {
        [document setFrameSize:NSMakeSize(width, document.frame.size.height)];
    }
}
@end

@interface GQLPDFContent : GQLContent
@property PDFView *pdfView;
@end

@implementation GQLPDFContent
- (instancetype)initWithDocument:(PDFDocument *)document {
    if ((self = [super init])) {
        _pdfView = [PDFView new];
        _pdfView.document = document;
        _pdfView.minScaleFactor = minZoom;
        _pdfView.maxScaleFactor = maxZoom;
        self.size = [_pdfView rowSizeForPage:[document pageAtIndex:0]];
    }
    return self;
}
- (NSView *)view {
    return self.pdfView;
}
- (CGFloat)zoom {
    return self.pdfView.scaleFactor;
}
- (void)setZoom:(CGFloat)zoom {
    self.pdfView.scaleFactor = zoom;
}
- (CGFloat)zoomToFit {
    return self.pdfView.scaleFactorForSizeToFit;
}
@end

#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"

// GQLWebContent uses the older web view, which runs in this process. WKWebView stays blank in a sandbox without access
// to the network, and so does QLPreviewView for HTML.
@interface GQLWebContent : GQLContent <WebPolicyDelegate, WebFrameLoadDelegate>
@property WebView *webView;
@property CGFloat pageZoom;
@end

@implementation GQLWebContent
- (instancetype)initWithHTML:(NSData *)html {
    if ((self = [super init])) {
        _pageZoom = 1;
        _webView = [WebView new];
        // The preferences are only for this view, and not saved.
        WebPreferences *preferences = [[WebPreferences alloc] initWithIdentifier:NSUUID.UUID.UUIDString];
        preferences.autosaves = NO;
        preferences.privateBrowsingEnabled = YES;
        preferences.javaScriptEnabled = NO; // like in Quick Look
        preferences.javaEnabled = NO;
        preferences.plugInsEnabled = NO;
        _webView.preferences = preferences;
        _webView.policyDelegate = self;
        _webView.frameLoadDelegate = self;
        [_webView.mainFrame loadData:html
                            MIMEType:@"text/html"
                    textEncodingName:@"utf-8"
                             baseURL:[NSURL URLWithString:@"about:blank"]];
    }
    return self;
}
- (void)dealloc {
    [_webView close];
}
- (NSView *)view {
    return self.webView;
}
- (CGFloat)zoom {
    return self.pageZoom;
}
- (void)setZoom:(CGFloat)zoom {
    self.pageZoom = zoom;
    [[self.webView.mainFrameDocument documentElement].style setProperty:@"zoom"
                                                                  value:@(zoom).stringValue
                                                               priority:@""];
}
- (void)webView:(WebView *)sender didFinishLoadForFrame:(WebFrame *)frame {
    if (frame == sender.mainFrame) {
        self.zoom = self.pageZoom; // the document is new
        // It's behind the scroll bar, and white otherwise.
        frame.frameView.documentView.enclosingScrollView.backgroundColor = NSColor.windowBackgroundColor;
    }
}
// Links open in the browser.
- (void)webView:(WebView *)webView
    decidePolicyForNavigationAction:(NSDictionary *)action
                            request:(NSURLRequest *)request
                              frame:(WebFrame *)frame
                   decisionListener:(id<WebPolicyDecisionListener>)listener {
    BOOL isLink = [action[WebActionNavigationTypeKey] intValue] == WebNavigationTypeLinkClicked;
    if (!isLink || [request.URL.scheme isEqual:@"about"]) { // the page itself, or a link inside of it
        [listener use];
        return;
    }
    [listener ignore];
    if ([@[ @"http", @"https", @"mailto" ] containsObject:request.URL.scheme.lowercaseString ?: @""]) {
        [NSWorkspace.sharedWorkspace openURL:request.URL];
    }
}
- (void)webView:(WebView *)webView
    decidePolicyForNewWindowAction:(NSDictionary *)action
                           request:(NSURLRequest *)request
                      newFrameName:(NSString *)name
                  decisionListener:(id<WebPolicyDecisionListener>)listener {
    [self webView:webView
        decidePolicyForNavigationAction:action
                                request:request
                                  frame:nil
                       decisionListener:listener];
}
@end

#pragma clang diagnostic pop

// GQLFileContent shows a file in the way that Quick Look does, such as audio and video.
@interface GQLFileContent : GQLContent
@property QLPreviewView *previewView;
@end

@implementation GQLFileContent
- (instancetype)initWithURL:(NSURL *)url {
    if ((self = [super init])) {
        _previewView = [[QLPreviewView alloc] initWithFrame:NSMakeRect(0, 0, 640, 480) style:QLPreviewViewStyleNormal];
        _previewView.shouldCloseWithWindow = NO;
        _previewView.previewItem = (id<QLPreviewItem>)url;
        self.size = NSMakeSize(640, 480);
    }
    return self;
}
- (void)dealloc {
    [_previewView close];
}
- (NSView *)view {
    return self.previewView;
}
- (BOOL)zooms {
    return NO;
}
@end

static NSAttributedString *plainText(NSData *data) {
    NSString *text = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding]
                         ?: [[NSString alloc] initWithData:data encoding:NSISOLatin1StringEncoding];
    return [[NSAttributedString alloc] initWithString:text
                                           attributes:@{
                                               NSFontAttributeName : [NSFont userFixedPitchFontOfSize:0],
                                               NSForegroundColorAttributeName : NSColor.textColor,
                                           }];
}

GQLContent *makeContent(GQLReply *reply, NSString **error) {
    *error = nil;
    if (reply.image != nil) {
        return [[GQLImageContent alloc] initWithImage:reply.image];
    }
    UTType *type = reply.contentType;
    NSData *data = reply.data;
    if ([type conformsToType:UTTypeHTML]) {
        return [[GQLWebContent alloc] initWithHTML:data];
    }
    if ([type conformsToType:UTTypePDF]) {
        PDFDocument *document = [[PDFDocument alloc] initWithData:data];
        if (document.pageCount != 0) {
            return [[GQLPDFContent alloc] initWithDocument:document];
        }
    } else if ([type conformsToType:UTTypeRTF]) {
        NSAttributedString *text = [[NSAttributedString alloc] initWithRTF:data documentAttributes:NULL];
        if (text != nil) {
            return [[GQLTextContent alloc] initWithText:text];
        }
    } else if ([type conformsToType:UTTypeText]) {
        return [[GQLTextContent alloc] initWithText:plainText(data)];
    } else if (reply.url != nil) {
        return [[GQLFileContent alloc] initWithURL:reply.url];
    } else if ([type conformsToType:UTTypeImage]) {
        NSBitmapImageRep *image = [NSBitmapImageRep imageRepWithData:data];
        if (image.CGImage != NULL) {
            return [[GQLImageContent alloc] initWithImage:(__bridge id)image.CGImage];
        }
    }
    *error = [NSString stringWithFormat:@"the preview is an invalid or unsupported “%@”",
                                        type.localizedDescription ?: @"file"];
    return nil;
}
