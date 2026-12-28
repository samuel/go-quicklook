//go:build darwin && cgo

#import "viewer_darwin.h"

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

@implementation GQLReply
@end

// makeReply converts a reply without an error, outside of the main thread.
static GQLReply *makeReply(gql_reply r) {
    GQLMemory *memory = [[GQLMemory alloc] initWithHandle:r.handle];
    GQLReply *reply = [GQLReply new];
    reply.title = takeString(r.title);
    reply.size = NSMakeSize(r.width, r.height);
    NSString *path = takeString(r.path), *contentType = takeString(r.content_type);
    if (r.image.pix.data != NULL) {
        reply.image = makeImage(r.image, memory);
    } else if (path != nil) {
        reply.url = [NSURL fileURLWithPath:path];
        UTType *type;
        [reply.url getResourceValue:&type forKey:NSURLContentTypeKey error:NULL];
        reply.contentType = type;
        // Quick Look's view shows the other types itself.
        if ([type conformsToType:UTTypeText] || [type conformsToType:UTTypePDF]) {
            reply.data = [NSData dataWithContentsOfURL:reply.url];
        }
    } else {
        reply.contentType = [UTType typeWithIdentifier:contentType];
        reply.data = makeData(r.data, memory);
    }
    return reply;
}

static NSToolbarItemIdentifier const openAsItem = @"openAs", zoomItem = @"zoom";

@interface GQLViewer () <NSWindowDelegate, NSToolbarDelegate, NSMenuItemValidation>
@property NSURL *url;
@property NSArray<NSString *> *types;
@property NSString *type; // the one to open the file as, or nil if the user has to choose
@property NSWindow *window;
@property GQLContent *content; // nil if there's a message
@property NSTextField *message;
@property NSProgressIndicator *progress;
@property NSPopUpButton *typeMenu;
@property NSSegmentedControl *zoomControl;
@property NSArray<NSDictionary *> *settings;                   // the ones that make a difference for the file
@property NSMutableDictionary<NSString *, NSString *> *chosen; // values for this window, by the name of the setting
@property NSArray<NSButton *> *settingControls;                // one for each of the settings
@property NSTitlebarAccessoryViewController *settingsBar;      // nil without settings
@property NSInteger request;
@property BOOL fits; // the content fits the window, also after it's resized
@end

@implementation GQLViewer
- (instancetype)initWithURL:(NSURL *)url types:(NSArray<NSString *> *)types {
    if ((self = [super init])) {
        _url = url;
        _types = types;
        _chosen = [NSMutableDictionary dictionary];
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
    [self openAs:sender.selectedItem.representedObject];
}
- (void)openAs:(NSString *)type {
    if (self.type == nil) {
        [self.typeMenu removeItemAtIndex:0];
    }
    self.type = type;
    [self.typeMenu selectItemAtIndex:[self.typeMenu indexOfItemWithRepresentedObject:type]];
    [self load];
}

// showSettings has controls below the toolbar for the settings that make a difference for the file. They only change
// this window.
- (void)showSettings:(NSArray<NSDictionary *> *)settings {
    BOOL same = [[self.settings valueForKey:@"name"] isEqual:[settings valueForKey:@"name"]];
    self.settings = settings;
    if (same) {
        [self.settingControls enumerateObjectsUsingBlock:^(NSButton *control, NSUInteger i, BOOL *stop) {
            showSetting(settings[i], control);
        }];
        return;
    }
    [self.settingsBar removeFromParentViewController];
    self.settingsBar = nil;
    self.settingControls = nil;
    if (settings.count == 0) {
        return;
    }
    NSMutableArray<NSButton *> *controls = [NSMutableArray array];
    NSStackView *bar = [NSStackView new];
    bar.edgeInsets = NSEdgeInsetsMake(4, 12, 6, 12);
    bar.spacing = 16;
    bar.distribution = NSStackViewDistributionGravityAreas;
    // The last controls are hidden if the window is too narrow.
    [bar setClippingResistancePriority:NSLayoutPriorityDefaultLow
                        forOrientation:NSLayoutConstraintOrientationHorizontal];
    for (NSDictionary *setting in settings) {
        NSButton *control = makeSettingControl(setting, self, @selector(changeSetting:));
        control.controlSize = NSControlSizeSmall;
        control.font = [NSFont systemFontOfSize:NSFont.smallSystemFontSize];
        control.tag = controls.count;
        [controls addObject:control];
        NSView *view = control;
        if (![setting[@"switch"] boolValue]) {
            NSTextField *label = [NSTextField labelWithString:[setting[@"description"] stringByAppendingString:@":"]];
            label.font = control.font;
            NSStackView *pair = [NSStackView stackViewWithViews:@[ label, control ]];
            pair.alignment = NSLayoutAttributeFirstBaseline;
            pair.spacing = 4;
            [pair setHuggingPriority:NSLayoutPriorityRequired
                      forOrientation:NSLayoutConstraintOrientationHorizontal];
            view = pair;
        }
        [bar addView:view inGravity:NSStackViewGravityLeading];
        [bar setVisibilityPriority:NSStackViewVisibilityPriorityMustHold - controls.count forView:view];
    }
    bar.frame = (NSRect){NSZeroPoint, bar.fittingSize};
    self.settingControls = controls;
    self.settingsBar = [NSTitlebarAccessoryViewController new];
    self.settingsBar.view = bar;
    self.settingsBar.layoutAttribute = NSLayoutAttributeBottom;
    [self.window addTitlebarAccessoryViewController:self.settingsBar];
}
- (void)changeSetting:(NSButton *)control {
    self.chosen[self.settings[control.tag][@"name"]] = chosenValue(control);
    [self load];
}

- (void)load {
    NSInteger request = ++self.request;
    // A window that opens right away would change its size soon after for most images.
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC / 4), dispatch_get_main_queue(), ^{
        if (request == self.request && self.window != nil) {
            [self.progress startAnimation:nil];
            [self showWindow];
        }
    });
    if (self.type == nil) {
        [self matchFor:request];
        return;
    }
    NSString *type = self.type;
    NSURL *url = self.url;
    NSData *json = [NSJSONSerialization dataWithJSONObject:self.chosen options:0 error:NULL];
    NSString *chosen = [[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding];
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        gql_reply r = gqlOpen((char *)type.UTF8String, (char *)url.fileSystemRepresentation, (char *)chosen.UTF8String);
        NSArray *settings =
            [NSJSONSerialization JSONObjectWithData:[takeString(r.settings) dataUsingEncoding:NSUTF8StringEncoding]
                                            options:0
                                              error:NULL];
        NSString *error = takeString(r.error);
        GQLReply *reply = error == nil ? makeReply(r) : nil;
        dispatch_async(dispatch_get_main_queue(), ^{
            if (request != self.request || self.window == nil) {
                return;
            }
            self.request++; // the window doesn't have to show progress anymore
            [self showSettings:settings];
            NSString *problem = error;
            GQLContent *content = reply == nil ? nil : makeContent(reply, &problem);
            if (content == nil) {
                [self showMessage:[NSString stringWithFormat:@"The file can't be shown as “%@”.\n\n%@",
                                                             typeDescription(type), problem]];
            } else {
                [self showContent:content title:reply.title size:reply.size];
            }
        });
    });
}

// matchFor looks for a type that recognizes the contents of the file.
- (void)matchFor:(NSInteger)request {
    NSURL *url = self.url;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        NSString *type = takeString(gqlMatch((char *)url.fileSystemRepresentation));
        dispatch_async(dispatch_get_main_queue(), ^{
            if (request != self.request || self.window == nil) {
                return;
            }
            if ([self.types containsObject:type]) {
                [self openAs:type];
                return;
            }
            self.request++; // the window doesn't have to show progress anymore
            [self showMessage:@"The app doesn't recognize this file. Choose a format at the top of the window."];
        });
    });
}

- (void)showMessage:(NSString *)message {
    [self.progress stopAnimation:nil];
    self.message.stringValue = message;
    self.message.hidden = NO;
    [self.content.view removeFromSuperview];
    self.content = nil;
    self.zoomControl.enabled = NO;
    self.window.subtitle = @"";
    [self showWindow];
}

- (void)showContent:(GQLContent *)content title:(NSString *)title size:(NSSize)size {
    [self.progress stopAnimation:nil];
    self.message.hidden = YES;
    self.zoomControl.enabled = content.zooms;
    self.window.subtitle = [title isEqual:self.window.title] ? @"" : title;
    if (size.width > 0 && size.height > 0 && NSEqualSizes(content.size, NSZeroSize)) {
        content.size = size;
    }

    GQLContent *previous = self.content;
    BOOL same = previous.class == content.class && NSEqualSizes(previous.size, content.size);
    CGFloat zoom = previous.zoom;
    NSPoint position = previous.scrollPosition;
    self.content = content;
    __weak GQLViewer *viewer = self;
    content.onMagnify = ^{
        viewer.fits = NO;
    };
    if (!self.window.visible) {
        [self sizeWindow];
    }
    NSView *container = self.window.contentView;
    content.view.frame = container.bounds;
    content.view.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    if (previous == nil) {
        [container addSubview:content.view];
    } else {
        [container replaceSubview:previous.view with:content.view];
    }
    if (same && !self.fits) {
        content.zoom = zoom;
        content.scrollPosition = position;
    } else {
        [self zoomToFit:nil];
        if (same) {
            content.scrollPosition = position;
        }
    }
    [self showWindow];
}

// sizeWindow leaves space around a large window on the display.
- (void)sizeWindow {
    NSSize screen = (self.window.screen ?: NSScreen.mainScreen).visibleFrame.size;
    NSRect frame = [self.window frameRectForContentRect:NSZeroRect];
    NSSize size = [self.content windowSizeFor:NSMakeSize(screen.width * 0.9, screen.height * 0.9 - frame.size.height)];
    NSSize min = self.window.contentMinSize;
    [self.window setContentSize:NSMakeSize(MAX(size.width, min.width), MAX(size.height, min.height))];
}

- (void)showWindow {
    if (!self.window.visible) {
        static NSPoint next;
        [self.window center];
        next = [self.window cascadeTopLeftFromPoint:next];
        [self.window makeKeyAndOrderFront:nil];
    }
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
    self.content.zoom = MIN(MAX(zoom, minZoom), maxZoom);
}
// zoomBy goes to the next of the levels that are a power of the step.
- (void)zoomBy:(int)direction {
    double step = self.content.zoomStep;
    double level = direction * log(self.content.zoom) / log(step);
    [self zoomTo:pow(step, direction * (floor(level + 0.001) + 1))];
}
- (void)zoomIn:(id)sender {
    [self zoomBy:1];
}
- (void)zoomOut:(id)sender {
    [self zoomBy:-1];
}
- (void)zoomToActualSize:(id)sender {
    [self zoomTo:1];
}
- (void)zoomToFit:(id)sender {
    [self zoomTo:self.content.zoomToFit];
    self.fits = YES;
}
- (BOOL)validateMenuItem:(NSMenuItem *)item {
    return self.zoomControl.enabled; // every item for this object is about zooming
}
@end

