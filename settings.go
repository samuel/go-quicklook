package quicklook

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"samuelks.com/quicklook/internal/settings"
)

type (
	settingsKey       struct{} // the values for a running handler, by name
	chosenSettingsKey struct{} // values that replace the ones that the user chose, by name
	usedSettingsKey   struct{} // *usedSettings, if the caller needs them
)

// usedSettings records which settings affected a preview.
type usedSettings struct {
	mu    sync.Mutex
	names map[string]bool
}

func (u *usedSettings) add(name string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.names == nil {
		u.names = make(map[string]bool)
	}
	u.names[name] = true
}

func (u *usedSettings) has(name string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.names[name]
}

func recordSetting(ctx context.Context, name string) {
	if used, ok := ctx.Value(usedSettingsKey{}).(*usedSettings); ok {
		used.add(name)
	}
}

// Choice is a setting with a list of values. Create it with [ChoiceSetting].
type Choice struct {
	registry *registry
	setting  settings.Setting
}

// ChoiceSetting lets the user choose a value that changes previews, in the app's window or with "goql settings":
//
//	var palette = quicklook.ChoiceSetting("palette", "Palette", "VGA", "VGA", "Amiga")
//
// The name identifies the setting. It has lowercase letters, digits, and hyphens, and starts with a letter. The
// description is the label in the app's window, which shows a value that's all lowercase with a capital first letter.
//
// Call it before [Main]. It panics if the name is invalid or already used, or if there are fewer than two values,
// a value is repeated, or initial isn't one of them.
func ChoiceSetting(name, description, initial string, values ...string) *Choice {
	return defaultRegistry.choice(name, description, initial, values)
}

func (r *registry) choice(name, description, initial string, values []string) *Choice {
	s := settings.Setting{Name: name, Description: description, Default: initial, Values: slices.Clone(values)}
	r.addSetting(s)
	return &Choice{registry: r, setting: s}
}

// Value returns the current value. The context is the one that was passed to the handler. The value stays the same
// while a handler runs. It's always the default in a thumbnail handler, because macOS keeps thumbnails and wouldn't
// ask for new ones after a change.
//
// When the app shows a file, its window has controls for the settings that the handler got the value of. So only call
// Value if the setting makes a difference for the file.
func (c *Choice) Value(ctx context.Context) string { return settingValue(ctx, &c.setting) }

// With returns a context for [Render] that has a value for the setting, which is useful for tests. It panics if the
// value isn't one of the choices.
func (c *Choice) With(ctx context.Context, value string) context.Context {
	return c.registry.mustChoose(ctx, c.setting.Name, value)
}

const switchOff, switchOn = "off", "on"

// Switch is a setting that's on or off. Create it with [SwitchSetting].
type Switch struct {
	registry *registry
	setting  settings.Setting
}

// SwitchSetting lets the user turn something on or off in previews, in the app's window or with "goql settings":
//
//	var grid = quicklook.SwitchSetting("grid", "Show a grid", false)
//
// Otherwise it's like [ChoiceSetting].
func SwitchSetting(name, description string, initial bool) *Switch {
	return defaultRegistry.switchSetting(name, description, initial)
}

func (r *registry) switchSetting(name, description string, initial bool) *Switch {
	s := settings.Setting{
		Name:        name,
		Description: description,
		Default:     switchValue(initial),
		Values:      []string{switchOff, switchOn},
		Switch:      true,
	}
	r.addSetting(s)
	return &Switch{registry: r, setting: s}
}

// Value returns whether the setting is on. See [Choice.Value].
func (s *Switch) Value(ctx context.Context) bool { return settingValue(ctx, &s.setting) == switchOn }

// With returns a context for [Render] with the setting on or off, which is useful for tests.
func (s *Switch) With(ctx context.Context, on bool) context.Context {
	return s.registry.mustChoose(ctx, s.setting.Name, switchValue(on))
}

func switchValue(on bool) string {
	if on {
		return switchOn
	}
	return switchOff
}

func settingValue(ctx context.Context, s *settings.Setting) string {
	recordSetting(ctx, s.Name)
	values, _ := ctx.Value(settingsKey{}).(map[string]string)
	return s.Value(values)
}

var settingNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func (r *registry) addSetting(s settings.Setting) {
	if !settingNameRE.MatchString(s.Name) {
		panic(fmt.Sprintf("quicklook: invalid name %q for a setting", s.Name))
	}
	if !validSettingText(s.Description) {
		panic(fmt.Sprintf("quicklook: invalid description %q for the setting %s", s.Description, s.Name))
	}
	if len(s.Values) < 2 {
		panic(fmt.Sprintf("quicklook: the setting %s needs at least two values", s.Name))
	}
	for i, v := range s.Values {
		if !validSettingText(v) || slices.Contains(s.Values[:i], v) {
			panic(fmt.Sprintf("quicklook: invalid or repeated value %q for the setting %s", v, s.Name))
		}
	}
	if !slices.Contains(s.Values, s.Default) {
		panic(fmt.Sprintf("quicklook: invalid default %q for the setting %s", s.Default, s.Name))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.settings, func(other settings.Setting) bool { return other.Name == s.Name }) {
		panic("quicklook: multiple settings with the name " + s.Name)
	}
	r.settings = append(r.settings, s)
}

// validSettingText returns whether text can be shown in a window and a terminal.
func validSettingText(s string) bool {
	return s != "" && s == strings.TrimSpace(s) &&
		!strings.ContainsFunc(s, func(c rune) bool { return c == unicode.ReplacementChar || !unicode.IsPrint(c) })
}

// choose returns a context with a value that replaces the one that the user chose.
func (r *registry) choose(ctx context.Context, name, value string) (context.Context, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	i := slices.IndexFunc(r.settings, func(s settings.Setting) bool { return s.Name == name })
	if i < 0 {
		return nil, fmt.Errorf("quicklook: no setting named %q", name)
	}
	if values := r.settings[i].Values; !slices.Contains(values, value) {
		return nil, fmt.Errorf("quicklook: %s can't be %q: use %s", name, value, strings.Join(values, ", "))
	}
	previous, _ := ctx.Value(chosenSettingsKey{}).(map[string]string)
	chosen := make(map[string]string)
	maps.Copy(chosen, previous)
	chosen[name] = value
	return context.WithValue(ctx, chosenSettingsKey{}, chosen), nil
}

func (r *registry) mustChoose(ctx context.Context, name, value string) context.Context {
	ctx, err := r.choose(ctx, name, value)
	if err != nil {
		panic(err)
	}
	return ctx
}

// settingValues returns the current value of every setting by name.
func (r *registry) settingValues(ctx context.Context) map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.settings) == 0 {
		return nil
	}
	chosen := make(map[string]string)
	if r.loadSettings != nil {
		loaded, err := r.loadSettings()
		if err != nil {
			slog.Error("Using the default settings", "err", err)
		}
		maps.Copy(chosen, loaded)
	}
	replaced, _ := ctx.Value(chosenSettingsKey{}).(map[string]string)
	maps.Copy(chosen, replaced)
	values := make(map[string]string, len(r.settings))
	for _, s := range r.settings {
		values[s.Name] = s.Value(chosen)
	}
	return values
}
