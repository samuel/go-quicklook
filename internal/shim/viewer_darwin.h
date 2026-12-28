#import "content_darwin.h"

NSString *typeDescription(NSString *identifier);
NSTextField *wrappingLabel(NSString *text);

// makeSettingControl returns a checkbox or a menu for a setting, which is a dictionary with the fields of AppSetting.
NSButton *makeSettingControl(NSDictionary *setting, id target, SEL action);
// showSetting shows the value of a setting in its control.
void showSetting(NSDictionary *setting, NSButton *control);
// chosenValue returns the value of a setting that its control shows.
NSString *chosenValue(NSButton *control);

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
