#import "content_darwin.h"

NSString *typeDescription(NSString *identifier);
NSTextField *wrappingLabel(NSString *text);

// GQLDropView opens the files that are dropped on it.
@interface GQLDropView : NSView
@end

// GQLViewer is a window that shows a file.
@interface GQLViewer : NSObject
@property(readonly) NSURL *url;
@property(readonly) NSWindow *window;
@property(copy) void (^onClose)(GQLViewer *);
- (instancetype)initWithURL:(NSURL *)url types:(NSArray<NSString *> *)types;
// load opens the file in the background and shows the result, unless it's called again in the meantime.
- (void)load;
@end
