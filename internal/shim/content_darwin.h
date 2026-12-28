#import "objc_darwin.h"

// The smallest and largest zoom.
extern const CGFloat minZoom, maxZoom;

// GQLReply is a preview to show in the app.
@interface GQLReply : NSObject
@property NSString *title;
@property id image; // a CGImage. If it's nil then the preview is in data or in the file at url.
@property UTType *contentType;
@property NSData *data;
@property NSURL *url;
@property NSSize size; // the preferred size, or zero
@end

// GQLContent shows a preview in a window.
@interface GQLContent : NSObject
@property(readonly) NSView *view;
@property NSSize size; // zero if it depends on the window
@property CGFloat zoom;
@property(readonly) BOOL zooms;
@property(readonly) CGFloat zoomStep; // factor between two levels of zoom
@property(readonly) CGFloat zoomToFit;
@property NSPoint scrollPosition;
@property(copy) void (^onMagnify)(void); // called when the user zooms with a trackpad
- (NSSize)windowSizeFor:(NSSize)available;
@end

// makeContent returns nil and a message if the preview can't be shown.
GQLContent *makeContent(GQLReply *reply, NSString **error);
