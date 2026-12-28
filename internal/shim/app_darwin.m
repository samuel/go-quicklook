//go:build darwin && cgo

#import "viewer_darwin.h"

// title returns a value to show in a menu. A value that's all lowercase starts with a capital letter.
static NSString *title(NSString *value) {
    if (value.length == 0 || ![value isEqualToString:value.lowercaseString]) {
        return value;
    }
    NSRange first = [value rangeOfComposedCharacterSequenceAtIndex:0];
    return [value stringByReplacingCharactersInRange:first withString:[value substringWithRange:first].uppercaseString];
}

NSButton *makeSettingControl(NSDictionary *setting, id target, SEL action) {
    NSButton *control;
    if ([setting[@"switch"] boolValue]) {
        control = [NSButton checkboxWithTitle:setting[@"description"] target:target action:action];
    } else {
        NSPopUpButton *menu = [NSPopUpButton new];
        for (NSString *value in setting[@"values"]) {
            // The menu allows equal titles, unlike the methods of the button.
            [menu.menu addItemWithTitle:title(value) action:NULL keyEquivalent:@""].representedObject = value;
        }
        menu.target = target;
        menu.action = action;
        menu.accessibilityLabel = setting[@"description"];
        control = menu;
    }
    showSetting(setting, control);
    return control;
}

void showSetting(NSDictionary *setting, NSButton *control) {
    if ([control isKindOfClass:NSPopUpButton.class]) {
        [(NSPopUpButton *)control selectItemAtIndex:[setting[@"values"] indexOfObject:setting[@"value"]]];
    } else {
        control.state = [setting[@"value"] isEqual:@"on"] ? NSControlStateValueOn : NSControlStateValueOff;
    }
}

NSString *chosenValue(NSButton *control) {
    return [control isKindOfClass:NSPopUpButton.class] ? ((NSPopUpButton *)control).selectedItem.representedObject
                                                       : (control.state == NSControlStateValueOn ? @"on" : @"off");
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
        showSetting(self.settings[button.tag], button);
    }
    if (previous != nil && ![previous isEqual:self.settings]) {
        self.onChange();
    }
}
- (NSView *)view {
    NSGridView *grid = [NSGridView gridViewWithNumberOfColumns:2 rows:0];
    grid.rowAlignment = NSGridRowAlignmentFirstBaseline;
    [self.settings enumerateObjectsUsingBlock:^(NSDictionary *setting, NSUInteger i, BOOL *stop) {
        NSButton *button = makeSettingControl(setting, self, @selector(change:));
        NSView *label = [setting[@"switch"] boolValue]
                            ? NSGridCell.emptyContentView
                            : [NSTextField labelWithString:[setting[@"description"] stringByAppendingString:@":"]];
        button.tag = i;
        [self.buttons addObject:button];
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
- (void)change:(NSButton *)button {
    NSMutableDictionary *setting = self.settings[button.tag];
    NSString *value = chosenValue(button);
    NSString *error = takeString(gqlChangeSetting((char *)[setting[@"name"] UTF8String], (char *)value.UTF8String));
    if (error == nil) {
        setting[@"value"] = value;
        self.onChange();
        return;
    }
    showSetting(setting, button);
    NSAlert *alert = [NSAlert new];
    alert.messageText = @"The setting couldn't be saved";
    alert.informativeText = error;
    [alert runModal];
}
@end

static NSString *appName(void) {
    return NSBundle.mainBundle.infoDictionary[@"CFBundleName"] ?: @"Quick Look";
}

NSString *typeDescription(NSString *identifier) {
    return [UTType typeWithIdentifier:identifier].localizedDescription ?: identifier;
}

NSTextField *wrappingLabel(NSString *text) {
    NSTextField *label = [NSTextField wrappingLabelWithString:text];
    label.selectable = NO;
    label.preferredMaxLayoutWidth = 420;
    return label;
}

// previewTypes returns the types that the app's extension shows in Quick Look.
static NSArray<NSString *> *previewTypes(void) {
    NSURL *url = [NSBundle.mainBundle.builtInPlugInsURL URLByAppendingPathComponent:@"preview.appex"];
    NSDictionary *info = [NSBundle bundleWithURL:url].infoDictionary;
    return info[@"NSExtension"][@"NSExtensionAttributes"][@"QLSupportedContentTypes"] ?: @[];
}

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
    NSArray<NSString *> *inQuickLook = previewTypes();
    NSMutableOrderedSet<NSString *> *everywhere = [NSMutableOrderedSet orderedSet];
    NSMutableOrderedSet<NSString *> *onlyHere = [NSMutableOrderedSet orderedSet];
    for (NSString *type in self.types) {
        [[inQuickLook containsObject:type] ? everywhere : onlyHere addObject:typeDescription(type)];
    }
    [onlyHere minusOrderedSet:everywhere];
    NSTextField *title = [NSTextField labelWithString:appName()];
    title.font = [NSFont boldSystemFontOfSize:NSFont.systemFontSize + 4];
    NSTextField *help = wrappingLabel(@"Drop a file on this window to open it. Keep the app installed to use Quick Look. "
                                      @"If files don't show a preview in Finder, check that Quick Look is turned on for the "
                                      @"app in System Settings > General > Login Items & Extensions.");
    NSButton *open = [NSButton buttonWithTitle:@"Open File…" target:self action:@selector(openDocument:)];
    open.keyEquivalent = @"\r";
    NSButton *system = [NSButton buttonWithTitle:@"Open System Settings"
                                          target:self
                                          action:@selector(openSystemSettings:)];

    NSStackView *stack = [NSStackView stackViewWithViews:@[ title ]];
    stack.orientation = NSUserInterfaceLayoutOrientationVertical;
    stack.alignment = NSLayoutAttributeLeading;
    stack.spacing = 12;
    if (everywhere.count != 0) {
        NSString *names = [everywhere.array componentsJoinedByString:@", "];
        NSString *text = [@"Shows these files here and in Quick Look: " stringByAppendingString:names];
        [stack addArrangedSubview:wrappingLabel(text)];
    }
    if (onlyHere.count != 0) {
        NSString *names = [onlyHere.array componentsJoinedByString:@", "];
        NSString *text = [@"Shows these files only here: " stringByAppendingString:names];
        [stack addArrangedSubview:wrappingLabel(text)];
    }
    [stack addArrangedSubview:help];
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

    NSMenu *edit = addMenu(bar, @"Edit");
    [edit addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
    [edit addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];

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
