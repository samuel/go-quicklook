//go:build darwin && cgo

#import "objc_darwin.h"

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
@property(copy) void (^onChange)(void);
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
    NSArray *previous = self.settings;
    self.settings = [NSJSONSerialization JSONObjectWithData:json options:NSJSONReadingMutableContainers error:NULL];
    for (NSButton *button in self.buttons) {
        [self show:self.settings[button.tag] in:button];
    }
    if (previous != nil && ![previous isEqual:self.settings]) {
        self.onChange();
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
    NSTextField *note = [NSTextField labelWithString:@"Quick Look uses a change the next time that it shows a file."];
    note.font = [NSFont systemFontOfSize:NSFont.smallSystemFontSize];
    note.textColor = NSColor.secondaryLabelColor;
    NSStackView *stack = [NSStackView stackViewWithViews:@[ grid, note ]];
    stack.orientation = NSUserInterfaceLayoutOrientationVertical;
    stack.alignment = NSLayoutAttributeLeading;
    return stack;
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
        self.onChange();
        return;
    }
    [self show:setting in:button];
    NSAlert *alert = [NSAlert new];
    alert.messageText = @"The setting couldn't be saved";
    alert.informativeText = error;
    [alert runModal];
}
@end

static NSString *appName(void) {
    return NSBundle.mainBundle.infoDictionary[@"CFBundleName"] ?: @"Quick Look";
}

static NSString *typeDescription(NSString *identifier) {
    return [UTType typeWithIdentifier:identifier].localizedDescription ?: identifier;
}

static NSTextField *wrappingLabel(NSString *text) {
    NSTextField *label = [NSTextField wrappingLabelWithString:text];
    label.selectable = NO;
    label.preferredMaxLayoutWidth = 420;
    return label;
}

// GQLDropView opens the files that are dropped on it.
@interface GQLDropView : NSView
@end

@implementation GQLDropView
- (instancetype)initWithFrame:(NSRect)frame {
    if ((self = [super initWithFrame:frame])) {
        [self registerForDraggedTypes:@[ NSPasteboardTypeFileURL ]];
    }
    return self;
}
- (NSDragOperation)draggingEntered:(id<NSDraggingInfo>)sender {
    return NSDragOperationCopy;
}
- (BOOL)performDragOperation:(id<NSDraggingInfo>)sender {
    NSArray<NSURL *> *urls = [sender.draggingPasteboard readObjectsForClasses:@[ NSURL.class ]
                                                                      options:@{
                                                                          NSPasteboardURLReadingFileURLsOnlyKey : @YES
                                                                      }];
    [NSApp.delegate application:NSApp openURLs:urls];
    return urls.count != 0;
}
@end

// GQLCanvas draws an image, with sharp edges when it's enlarged. Its size is one point for each pixel.
@interface GQLCanvas : NSView
@property(nonatomic) id image; // a CGImage
@end

@implementation GQLCanvas
- (void)setImage:(id)image {
    _image = image;
    CGImageRef m = (__bridge CGImageRef)image;
    [self setFrameSize:NSMakeSize(CGImageGetWidth(m), CGImageGetHeight(m))];
    self.needsDisplay = YES;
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

// The smallest and largest zoom.
static const CGFloat minZoom = 1.0 / 64, maxZoom = 64;

// fitZoom returns the zoom at which an image fits. Enlarged pixels all have the same size.
static CGFloat fitZoom(NSSize image, NSSize available) {
    CGFloat zoom = MIN(available.width / image.width, available.height / image.height);
    return MIN(MAX(zoom > 1 ? floor(zoom) : zoom, minZoom), maxZoom);
}

static NSToolbarItemIdentifier const openAsItem = @"openAs", zoomItem = @"zoom";

// GQLViewer is a window that shows a file.
@interface GQLViewer : NSObject <NSWindowDelegate, NSToolbarDelegate, NSMenuItemValidation>
@property NSURL *url;
@property NSArray<NSString *> *types;
@property NSString *type; // the one to open the file as, or nil if the user has to choose
@property NSWindow *window;
@property NSScrollView *scrollView;
@property GQLCanvas *canvas;
@property NSTextField *message;
@property NSProgressIndicator *progress;
@property NSPopUpButton *typeMenu;
@property NSSegmentedControl *zoomControl;
@property NSInteger request;
@property BOOL fits; // the image fits the window, also after it's resized
@property(copy) void (^onClose)(GQLViewer *);
@end

@implementation GQLViewer
- (instancetype)initWithURL:(NSURL *)url types:(NSArray<NSString *> *)types {
    if ((self = [super init])) {
        _url = url;
        _types = types;
        NSString *type = contentTypeOf(url, types);
        _type = [types containsObject:type] ? type : nil;
        [self makeWindow];
    }
    return self;
}

- (void)makeWindow {
    NSWindow *window = [[NSWindow alloc]
        initWithContentRect:NSMakeRect(0, 0, 640, 480)
                  styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable |
                            NSWindowStyleMaskResizable
                    backing:NSBackingStoreBuffered
                      defer:YES];
    self.window = window;
    window.releasedWhenClosed = NO;
    window.restorable = NO;
    window.contentMinSize = NSMakeSize(360, 180);
    window.title = self.url.lastPathComponent;
    window.representedURL = self.url;
    window.delegate = self;

    GQLDropView *view = [GQLDropView new];
    window.contentView = view;
    self.scrollView = [[NSScrollView alloc] initWithFrame:view.bounds];
    self.scrollView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    self.scrollView.contentView = [GQLCenteringClipView new];
    self.scrollView.drawsBackground = NO;
    self.scrollView.hasVerticalScroller = YES;
    self.scrollView.hasHorizontalScroller = YES;
    self.scrollView.autohidesScrollers = YES; // otherwise they can cover the edge of an image that fits
    self.scrollView.allowsMagnification = YES;
    self.scrollView.minMagnification = minZoom;
    self.scrollView.maxMagnification = maxZoom;
    self.canvas = [GQLCanvas new];
    self.scrollView.documentView = self.canvas;
    [view addSubview:self.scrollView];
    [NSNotificationCenter.defaultCenter addObserver:self
                                           selector:@selector(willMagnify:)
                                               name:NSScrollViewWillStartLiveMagnifyNotification
                                             object:self.scrollView];

    self.message = wrappingLabel(@"");
    self.message.alignment = NSTextAlignmentCenter;
    self.message.textColor = NSColor.secondaryLabelColor;
    self.message.preferredMaxLayoutWidth = 320;
    self.progress = [NSProgressIndicator new];
    self.progress.style = NSProgressIndicatorStyleSpinning;
    self.progress.displayedWhenStopped = NO;
    for (NSView *subview in @[ self.message, self.progress ]) {
        subview.translatesAutoresizingMaskIntoConstraints = NO;
        [view addSubview:subview];
        [subview.centerXAnchor constraintEqualToAnchor:view.centerXAnchor].active = YES;
        [subview.centerYAnchor constraintEqualToAnchor:view.centerYAnchor].active = YES;
    }

    [self makeControls];
    NSToolbar *toolbar = [[NSToolbar alloc] initWithIdentifier:@"viewer"];
    toolbar.delegate = self;
    toolbar.displayMode = NSToolbarDisplayModeIconOnly;
    toolbar.allowsUserCustomization = NO;
    window.toolbar = toolbar;
}

- (void)makeControls {
    self.typeMenu = [NSPopUpButton new];
    self.typeMenu.accessibilityLabel = @"Open As";
    self.typeMenu.toolTip = @"Open the file as another format";
    self.typeMenu.target = self;
    self.typeMenu.action = @selector(chooseType:);
    if (self.type == nil) {
        [self.typeMenu addItemWithTitle:@"Choose a Format"];
        self.typeMenu.lastItem.enabled = NO;
        self.typeMenu.autoenablesItems = NO;
    }
    for (NSString *type in self.types) {
        // The menu allows equal titles, unlike the methods of the button.
        [self.typeMenu.menu addItemWithTitle:typeDescription(type) action:NULL keyEquivalent:@""].representedObject = type;
    }
    [self.typeMenu selectItemAtIndex:self.type == nil ? 0 : [self.typeMenu indexOfItemWithRepresentedObject:self.type]];

    NSArray *controls = @[
        @[ @"minus.magnifyingglass", @"Zoom Out" ],
        @[ @"1.magnifyingglass", @"Actual Size" ],
        @[ @"arrow.up.left.and.down.right.magnifyingglass", @"Zoom to Fit" ],
        @[ @"plus.magnifyingglass", @"Zoom In" ],
    ];
    self.zoomControl = [NSSegmentedControl new];
    self.zoomControl.segmentCount = controls.count;
    self.zoomControl.trackingMode = NSSegmentSwitchTrackingMomentary;
    self.zoomControl.target = self;
    self.zoomControl.action = @selector(zoomControl:);
    self.zoomControl.enabled = NO;
    [controls enumerateObjectsUsingBlock:^(NSArray<NSString *> *control, NSUInteger i, BOOL *stop) {
        [self.zoomControl setImage:[NSImage imageWithSystemSymbolName:control[0] accessibilityDescription:control[1]]
                        forSegment:i];
        [self.zoomControl setToolTip:control[1] forSegment:i];
    }];
}

- (NSArray<NSToolbarItemIdentifier> *)toolbarDefaultItemIdentifiers:(NSToolbar *)toolbar {
    return @[ NSToolbarFlexibleSpaceItemIdentifier, openAsItem, zoomItem ];
}
- (NSArray<NSToolbarItemIdentifier> *)toolbarAllowedItemIdentifiers:(NSToolbar *)toolbar {
    return [self toolbarDefaultItemIdentifiers:toolbar];
}
- (NSToolbarItem *)toolbar:(NSToolbar *)toolbar
        itemForItemIdentifier:(NSToolbarItemIdentifier)identifier
    willBeInsertedIntoToolbar:(BOOL)flag {
    NSToolbarItem *item = [[NSToolbarItem alloc] initWithItemIdentifier:identifier];
    BOOL isType = [identifier isEqual:openAsItem];
    item.label = isType ? @"Open As" : @"Zoom";
    item.view = isType ? self.typeMenu : self.zoomControl;
    return item;
}

- (void)chooseType:(NSPopUpButton *)sender {
    if (self.type == nil) {
        [sender removeItemAtIndex:0];
    }
    self.type = sender.selectedItem.representedObject;
    [self load];
}

// load opens the file in the background and shows the result, unless it's called again in the meantime.
- (void)load {
    NSInteger request = ++self.request;
    if (self.type == nil) {
        [self showMessage:@"The type of this file isn't one that the app knows. Choose a format at the top of the window."];
        return;
    }
    // A window that opens right away would change its size soon after for most images.
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC / 4), dispatch_get_main_queue(), ^{
        if (request == self.request && self.window != nil) {
            [self.progress startAnimation:nil];
            [self showWindow];
        }
    });
    NSString *type = self.type;
    NSURL *url = self.url;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        gql_reply r = gqlOpen((char *)type.UTF8String, (char *)url.fileSystemRepresentation);
        NSString *error = takeString(r.error), *title = takeString(r.title);
        id image = error == nil ? makeImage(r.image, [[GQLMemory alloc] initWithHandle:r.handle]) : nil;
        dispatch_async(dispatch_get_main_queue(), ^{
            if (request != self.request || self.window == nil) {
                return;
            }
            self.request++; // the window doesn't have to show progress anymore
            if (image == nil) {
                [self showMessage:[NSString stringWithFormat:@"The file can't be shown as “%@”.\n\n%@",
                                                             typeDescription(type), error ?: @"invalid image"]];
            } else {
                [self showImage:image title:title];
            }
        });
    });
}

- (void)showMessage:(NSString *)message {
    [self.progress stopAnimation:nil];
    self.message.stringValue = message;
    self.message.hidden = NO;
    self.scrollView.hidden = YES;
    self.zoomControl.enabled = NO;
    self.window.subtitle = @"";
    [self showWindow];
}

- (void)showImage:(id)image title:(NSString *)title {
    [self.progress stopAnimation:nil];
    NSSize previous = self.canvas.frame.size;
    self.canvas.image = image;
    NSSize size = self.canvas.frame.size;
    self.message.hidden = YES;
    self.scrollView.hidden = NO;
    self.zoomControl.enabled = YES;
    self.window.subtitle = title;
    if (!NSEqualSizes(size, previous)) {
        if (!self.window.visible) {
            [self sizeWindowFor:size];
        }
        [self zoomToFit:nil];
    }
    [self showWindow];
}

// sizeWindowFor makes small images larger, and leaves space around large ones on the display.
- (void)sizeWindowFor:(NSSize)image {
    NSSize screen = (self.window.screen ?: NSScreen.mainScreen).visibleFrame.size;
    NSRect frame = [self.window frameRectForContentRect:NSZeroRect];
    NSSize available = NSMakeSize(screen.width * 0.9, screen.height * 0.9 - frame.size.height);
    CGFloat zoom = 1;
    if (image.width > available.width || image.height > available.height) {
        zoom = fitZoom(image, available);
    } else if (image.width < 640 && image.height < 480) {
        zoom = fitZoom(image, NSMakeSize(640, 480));
    }
    NSSize min = self.window.contentMinSize;
    [self.window setContentSize:NSMakeSize(MAX(ceil(image.width * zoom), min.width),
                                           MAX(ceil(image.height * zoom), min.height))];
}

- (void)showWindow {
    if (!self.window.visible) {
        static NSPoint next;
        [self.window center];
        next = [self.window cascadeTopLeftFromPoint:next];
        [self.window makeKeyAndOrderFront:nil];
    }
}

- (void)willMagnify:(NSNotification *)notification {
    self.fits = NO;
}
- (void)windowDidResize:(NSNotification *)notification {
    if (self.fits) {
        [self zoomToFit:nil];
    }
}
- (void)windowWillClose:(NSNotification *)notification {
    self.window = nil;
    self.onClose(self);
}

- (void)zoomControl:(NSSegmentedControl *)sender {
    switch (sender.selectedSegment) {
    case 0:
        [self zoomOut:nil];
        break;
    case 1:
        [self zoomToActualSize:nil];
        break;
    case 2:
        [self zoomToFit:nil];
        break;
    default:
        [self zoomIn:nil];
    }
}
- (void)zoomTo:(CGFloat)zoom {
    self.fits = NO;
    self.scrollView.magnification = MIN(MAX(zoom, minZoom), maxZoom);
}
// Zooming goes through the powers of two, so that all enlarged pixels have the same size.
- (void)zoomIn:(id)sender {
    [self zoomTo:exp2(floor(log2(self.scrollView.magnification) + 0.001) + 1)];
}
- (void)zoomOut:(id)sender {
    [self zoomTo:exp2(ceil(log2(self.scrollView.magnification) - 0.001) - 1)];
}
- (void)zoomToActualSize:(id)sender {
    [self zoomTo:1];
}
- (void)zoomToFit:(id)sender {
    [self zoomTo:fitZoom(self.canvas.frame.size, self.scrollView.frame.size)];
    self.fits = YES;
}
- (BOOL)validateMenuItem:(NSMenuItem *)item {
    return self.zoomControl.enabled; // every item for this object is about zooming
}
@end

// GQLApp has the windows and menus of the app.
@interface GQLApp : NSObject <NSApplicationDelegate>
@property NSArray<NSString *> *types;
@property GQLSettings *settings;
@property NSMutableArray<GQLViewer *> *viewers;
@property NSWindow *window; // describes the app and has the settings
@end

@implementation GQLApp
- (instancetype)initWithTypes:(NSArray<NSString *> *)types {
    if ((self = [super init])) {
        _types = [types sortedArrayUsingComparator:^NSComparisonResult(NSString *a, NSString *b) {
            return [typeDescription(a) localizedStandardCompare:typeDescription(b)];
        }];
        _viewers = [NSMutableArray array];
        _settings = [GQLSettings new];
        NSMutableArray<GQLViewer *> *viewers = _viewers;
        _settings.onChange = ^{
            for (GQLViewer *viewer in viewers) {
                [viewer load];
            }
        };
    }
    return self;
}

- (void)application:(NSApplication *)application openURLs:(NSArray<NSURL *> *)urls {
    for (NSURL *url in urls) {
        if (!url.fileURL) {
            continue;
        }
        NSUInteger opened = [self.viewers indexOfObjectPassingTest:^BOOL(GQLViewer *viewer, NSUInteger i, BOOL *stop) {
            return [viewer.url isEqual:url];
        }];
        if (opened != NSNotFound) {
            [self.viewers[opened].window makeKeyAndOrderFront:nil];
            continue;
        }
        GQLViewer *viewer = [[GQLViewer alloc] initWithURL:url types:self.types];
        NSMutableArray<GQLViewer *> *viewers = self.viewers;
        viewer.onClose = ^(GQLViewer *closed) {
            [viewers removeObject:closed];
        };
        [viewers addObject:viewer];
        [viewer load];
    }
}
// Files that the app was started with are already open.
- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    if (self.viewers.count == 0) {
        [self showSettings:nil];
    }
    [NSApp activate];
}
- (BOOL)applicationShouldHandleReopen:(NSApplication *)sender hasVisibleWindows:(BOOL)hasVisibleWindows {
    if (!hasVisibleWindows) {
        [self showSettings:nil];
    }
    return YES;
}
- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication *)sender {
    return self.viewers.count == 0; // one could still be loading
}
- (BOOL)applicationSupportsSecureRestorableState:(NSApplication *)app {
    return YES;
}

- (void)openDocument:(id)sender {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.allowsMultipleSelection = YES;
    [panel beginWithCompletionHandler:^(NSModalResponse response) {
        if (response == NSModalResponseOK) {
            [self application:NSApp openURLs:panel.URLs];
        }
    }];
}
- (void)openSystemSettings:(id)sender {
    [NSWorkspace.sharedWorkspace
        openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.LoginItems-Settings.extension"]];
}

- (void)showSettings:(id)sender {
    if (self.window == nil) {
        [self makeWindow];
    }
    [self.window makeKeyAndOrderFront:nil];
}
- (void)makeWindow {
    NSMutableArray<NSString *> *names = [NSMutableArray array];
    for (NSString *type in self.types) {
        NSString *name = typeDescription(type);
        if (![names containsObject:name]) {
            [names addObject:name];
        }
    }
    NSTextField *title = [NSTextField labelWithString:appName()];
    title.font = [NSFont boldSystemFontOfSize:NSFont.systemFontSize + 4];
    NSTextField *formats = wrappingLabel(
        [@"Shows these files here and in Quick Look: " stringByAppendingString:[names componentsJoinedByString:@", "]]);
    NSTextField *help = wrappingLabel(@"Drop a file on this window to open it. Keep the app installed to use Quick Look. "
                                      @"If files don't show a preview in Finder, check that Quick Look is turned on for the "
                                      @"app in System Settings > General > Login Items & Extensions.");
    NSButton *open = [NSButton buttonWithTitle:@"Open File…" target:self action:@selector(openDocument:)];
    open.keyEquivalent = @"\r";
    NSButton *system = [NSButton buttonWithTitle:@"Open System Settings"
                                          target:self
                                          action:@selector(openSystemSettings:)];

    NSStackView *stack = [NSStackView stackViewWithViews:@[ title, formats, help ]];
    stack.orientation = NSUserInterfaceLayoutOrientationVertical;
    stack.alignment = NSLayoutAttributeLeading;
    stack.spacing = 12;
    if (self.settings.settings.count != 0) {
        [stack addArrangedSubview:[self.settings view]];
    }
    [stack addArrangedSubview:[NSStackView stackViewWithViews:@[ open, system ]]];

    stack.translatesAutoresizingMaskIntoConstraints = NO;
    GQLDropView *view = [GQLDropView new];
    [view addSubview:stack];
    [NSLayoutConstraint activateConstraints:@[
        [stack.topAnchor constraintEqualToAnchor:view.topAnchor constant:20],
        [stack.bottomAnchor constraintEqualToAnchor:view.bottomAnchor constant:-20],
        [stack.leadingAnchor constraintEqualToAnchor:view.leadingAnchor constant:20],
        [stack.trailingAnchor constraintEqualToAnchor:view.trailingAnchor constant:-20],
    ]];
    self.window = [[NSWindow alloc]
        initWithContentRect:(NSRect){NSZeroPoint, view.fittingSize}
                  styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable
                    backing:NSBackingStoreBuffered
                      defer:YES];
    self.window.releasedWhenClosed = NO;
    self.window.restorable = NO;
    self.window.title = appName();
    self.window.contentView = view;
    [self.window center];
}
@end

static NSMenu *addMenu(NSMenu *bar, NSString *title) {
    NSMenu *menu = [[NSMenu alloc] initWithTitle:title];
    [bar addItemWithTitle:title action:NULL keyEquivalent:@""].submenu = menu;
    return menu;
}

// The items without a target go to the window in front or the delegate.
static NSMenu *makeMenus(void) {
    NSMenu *bar = [NSMenu new];
    NSString *name = appName();
    NSMenu *app = addMenu(bar, name);
    [app addItemWithTitle:[@"About " stringByAppendingString:name]
                   action:@selector(orderFrontStandardAboutPanel:)
            keyEquivalent:@""];
    [app addItem:NSMenuItem.separatorItem];
    [app addItemWithTitle:@"Settings…" action:@selector(showSettings:) keyEquivalent:@","];
    [app addItem:NSMenuItem.separatorItem];
    [app addItemWithTitle:[@"Hide " stringByAppendingString:name] action:@selector(hide:) keyEquivalent:@"h"];
    [app addItemWithTitle:@"Hide Others" action:@selector(hideOtherApplications:) keyEquivalent:@"h"]
        .keyEquivalentModifierMask = NSEventModifierFlagCommand | NSEventModifierFlagOption;
    [app addItemWithTitle:@"Show All" action:@selector(unhideAllApplications:) keyEquivalent:@""];
    [app addItem:NSMenuItem.separatorItem];
    [app addItemWithTitle:[@"Quit " stringByAppendingString:name] action:@selector(terminate:) keyEquivalent:@"q"];

    NSMenu *file = addMenu(bar, @"File");
    [file addItemWithTitle:@"Open…" action:@selector(openDocument:) keyEquivalent:@"o"];
    [file addItemWithTitle:@"Close" action:@selector(performClose:) keyEquivalent:@"w"];

    NSMenu *view = addMenu(bar, @"View");
    [view addItemWithTitle:@"Actual Size" action:@selector(zoomToActualSize:) keyEquivalent:@"0"];
    [view addItemWithTitle:@"Zoom to Fit" action:@selector(zoomToFit:) keyEquivalent:@"9"];
    [view addItemWithTitle:@"Zoom In" action:@selector(zoomIn:) keyEquivalent:@"+"];
    [view addItemWithTitle:@"Zoom Out" action:@selector(zoomOut:) keyEquivalent:@"-"];

    NSMenu *window = addMenu(bar, @"Window");
    [window addItemWithTitle:@"Minimize" action:@selector(performMiniaturize:) keyEquivalent:@"m"];
    [window addItemWithTitle:@"Zoom" action:@selector(performZoom:) keyEquivalent:@""];
    NSApp.windowsMenu = window;
    return bar;
}

void gqlShowApp(const char *types) {
    @autoreleasepool {
        NSApplication *application = NSApplication.sharedApplication;
        application.activationPolicy = NSApplicationActivationPolicyRegular;
        NSString *list = @(types);
        // The application doesn't keep a reference to its delegate.
        NS_VALID_UNTIL_END_OF_SCOPE GQLApp *app =
            [[GQLApp alloc] initWithTypes:list.length == 0 ? @[] : [list componentsSeparatedByString:@"\n"]];
        application.delegate = app;
        application.mainMenu = makeMenus();
        [application run];
    }
}
