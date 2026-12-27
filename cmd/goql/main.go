// Command goql builds, installs, and debugs Quick Look extensions written with samuelks.com/quicklook.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"samuelks.com/quicklook/internal/bundle"
)

const usage = `Usage: goql <command> [flags] [arguments]

Run it in the directory with the main package and quicklook.json, or use -C.

Commands:
  init       create a manifest, main.go, and go.mod
  build      build and sign the app
  install    build the app, or a published one, and install it in ~/Applications
  uninstall  remove an installed app
  list       show the installed apps
  upgrade    update apps that were installed from a published package
  settings   show or change the settings of an installed app
  render     run a handler on a file without Quick Look and save the result
  doctor     find out why Quick Look doesn't use the extensions

Use "goql <command> -h" for the flags of a command.
`

var commands = map[string]func(context.Context, []string) error{
	"init":      initCommand,
	"build":     buildCommand,
	"install":   installCommand,
	"uninstall": uninstallCommand,
	"list":      listCommand,
	"upgrade":   upgradeCommand,
	"settings":  settingsCommand,
	"render":    renderCommand,
	"doctor":    doctorCommand,
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	run, ok := commands[os.Args[1]]
	if !ok {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[2:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "goql:", err)
		os.Exit(1)
	}
}

// newFlagSet returns the flags for a command.
func newFlagSet(command, args string) *flag.FlagSet {
	flags := flag.NewFlagSet(command, flag.ExitOnError)
	flags.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: goql %s [flags] %s\n", command, args)
		flags.PrintDefaults()
	}
	return flags
}

// newFlags returns the flags for a command that uses a project and the value of -C.
func newFlags(command, args string) (*flag.FlagSet, *string) {
	flags := newFlagSet(command, args)
	return flags, flags.String("C", ".", "directory of the project")
}

// parse parses the flags and checks the number of arguments. It exits if they're wrong.
func parse(flags *flag.FlagSet, args []string, minArgs, maxArgs int) {
	flags.Parse(args) //nolint:errcheck // exits on error
	if flags.NArg() < minArgs || flags.NArg() > maxArgs {
		flags.Usage()
		os.Exit(2)
	}
}

func initCommand(ctx context.Context, args []string) error {
	flags, dir := newFlags("init", "")
	name := flags.String("name", "", "name of the app (default is the name of the directory)")
	id := flags.String("id", "", "bundle identifier, such as com.example.MyApp (required)")
	ext := flags.String("ext", "example", "file extension to support")
	parse(flags, args, 0, 0)
	if *id == "" {
		return errors.New("-id is required")
	}
	if *name == "" {
		abs, err := filepath.Abs(*dir)
		if err != nil {
			return err
		}
		*name = filepath.Base(abs)
	}
	if err := bundle.Init(*dir, *name, *id, *ext); err != nil {
		return err
	}
	fmt.Printf("Created %s and main.go\n", bundle.ManifestName)
	module, err := bundle.InitModule(ctx, *dir, bundle.LibraryVersion())
	if err != nil {
		return fmt.Errorf("creating the module: %w", err)
	}
	if module != "" {
		fmt.Printf("Created go.mod for %s\n", module)
	} else {
		fmt.Println("Using the existing module: run go mod tidy to add the library")
	}
	return nil
}

func buildCommand(ctx context.Context, args []string) error {
	flags, dir := newFlags("build", "")
	out := flags.String("o", "", "output directory (default is build in the project's directory)")
	arch := flags.String("arch", "universal", "architecture: arm64, amd64, or universal")
	identity := identityFlag(flags)
	parse(flags, args, 0, 0)
	b, err := bundle.NewBuilder(*dir, os.Stderr)
	if err != nil {
		return err
	}
	b.Identity = *identity
	switch *arch {
	case "universal":
		b.Arches = []string{"arm64", "amd64"}
	case "arm64", "amd64":
		b.Arches = []string{*arch}
	default:
		return fmt.Errorf("unknown architecture %q", *arch)
	}
	if *out == "" {
		*out = b.BuildDir()
	}
	app, err := b.Build(ctx, *out)
	if err != nil {
		return err
	}
	fmt.Println(app)
	return nil
}

func identityFlag(flags *flag.FlagSet) *string {
	return flags.String("identity", "", `signing certificate, or "-" for ad hoc (default is an Apple Development certificate if there is one)`)
}

func installCommand(ctx context.Context, args []string) error {
	flags, dir := newFlags("install", "[PACKAGE[@VERSION]]")
	identity := identityFlag(flags)
	yes := flags.Bool("y", false, "install a published package without asking")
	parse(flags, args, 0, 1)
	var b *bundle.Builder
	var err error
	if pkg := flags.Arg(0); pkg == "" {
		b, err = bundle.NewBuilder(*dir, os.Stderr)
	} else {
		if *dir != "." {
			return errors.New("-C can't be used with a package")
		}
		var cleanup func()
		if b, cleanup, err = bundle.Fetch(ctx, pkg); err == nil {
			defer cleanup()
			err = confirmInstall(ctx, b, *yes)
		}
	}
	if err != nil {
		return err
	}
	b.Identity = *identity
	app, err := b.Install(ctx)
	if err != nil {
		return err
	}
	fmt.Println(app)
	return nil
}

// confirmInstall shows what a published package installs and asks whether to continue.
func confirmInstall(ctx context.Context, b *bundle.Builder, yes bool) error {
	if err := b.CheckInstall(ctx); err != nil {
		return err
	}
	if err := b.Summary(ctx, os.Stderr); err != nil {
		return err
	}
	if yes {
		return nil
	}
	if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return errors.New("standard input isn't a terminal: use -y to install without asking")
	}
	fmt.Fprint(os.Stderr, "Build and install it? [y/N] ")
	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if errors.Is(err, io.EOF) {
		fmt.Fprintln(os.Stderr)
	} else if err != nil {
		return err
	}
	if answer = strings.ToLower(strings.TrimSpace(answer)); answer != "y" && answer != "yes" {
		return errors.New("canceled")
	}
	return nil
}

func uninstallCommand(ctx context.Context, args []string) error {
	flags, dir := newFlags("uninstall", "[NAME]")
	parse(flags, args, 0, 1)
	if name := flags.Arg(0); name != "" {
		if *dir != "." {
			return errors.New("-C can't be used with a name")
		}
		app, err := bundle.FindApp(ctx, name)
		if err != nil {
			return err
		}
		if err := app.Uninstall(ctx); err != nil {
			return err
		}
		fmt.Println("Removed", filepath.Base(app.Path))
		return nil
	}
	b, err := bundle.NewBuilder(*dir, os.Stderr)
	if err != nil {
		return err
	}
	removed, err := b.Uninstall(ctx)
	if err != nil {
		return err
	}
	if removed {
		fmt.Println("Removed", b.Manifest.AppName())
	} else {
		fmt.Println(b.Manifest.AppName(), "isn't installed")
	}
	return nil
}

func listCommand(ctx context.Context, args []string) error {
	parse(newFlagSet("list", ""), args, 0, 0)
	apps, err := bundle.InstalledApps(ctx)
	if err != nil {
		return err
	}
	if len(apps) == 0 {
		fmt.Fprintln(os.Stderr, "No apps are installed")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, app := range apps {
		fmt.Fprintf(w, "%s\t%s\t%s\n", app.Name, app.Version, bundle.DescribeSource(app.Source)) //nolint:errcheck // reported by Flush
	}
	return w.Flush()
}

func upgradeCommand(ctx context.Context, args []string) error {
	flags := newFlagSet("upgrade", "[NAME]")
	identity := identityFlag(flags)
	yes := flags.Bool("y", false, "upgrade without asking when the file types change")
	parse(flags, args, 0, 1)
	var apps []*bundle.App
	if name := flags.Arg(0); name != "" {
		app, err := bundle.FindApp(ctx, name)
		if err != nil {
			return err
		}
		if app.Source == nil {
			return fmt.Errorf("%s was built from a local directory: run goql install there", app.Name)
		}
		apps = append(apps, app)
	} else {
		all, err := bundle.InstalledApps(ctx)
		if err != nil {
			return err
		}
		apps = slices.DeleteFunc(all, func(app *bundle.App) bool { return app.Source == nil })
	}
	var errs []error
	for _, app := range apps {
		if err := upgrade(ctx, app, *identity, *yes); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", app.Name, err))
		}
	}
	return errors.Join(errs...)
}

func upgrade(ctx context.Context, app *bundle.App, identity string, yes bool) error {
	b, cleanup, err := bundle.FetchUpgrade(ctx, app.Source)
	if err != nil {
		return err
	}
	defer cleanup()
	if b.Source.Version == app.Source.Version {
		fmt.Printf("%s is up to date (%s)\n", app.Name, app.Source.Version)
		return nil
	}
	if b.Manifest.Name != app.Name || b.Manifest.BundleID != app.BundleID {
		return fmt.Errorf("%s is a different app, %s (%s): uninstall this one and install that version instead",
			b.Source, b.Manifest.Name, b.Manifest.BundleID)
	}
	same, err := app.SameTypes(b.Manifest)
	if err != nil {
		return err
	}
	if !same {
		fmt.Fprintf(os.Stderr, "The file types of %s changed.\n", app.Name)
		if err := confirmInstall(ctx, b, yes); err != nil {
			return err
		}
	}
	b.Identity = identity
	if _, err := b.Install(ctx); err != nil {
		return err
	}
	fmt.Printf("Upgraded %s from %s to %s\n", app.Name, app.Source.Version, b.Source.Version)
	return nil
}

func settingsCommand(ctx context.Context, args []string) error {
	flags := newFlagSet("settings", "APP [NAME [VALUE]]")
	parse(flags, args, 1, 3)
	app, err := bundle.FindApp(ctx, flags.Arg(0))
	if err != nil {
		return err
	}
	name, value := flags.Arg(1), flags.Arg(2)
	switch flags.NArg() {
	case 3:
		return app.ChangeSetting(ctx, name, value)
	case 2:
		s, err := app.Setting(ctx, name)
		if err != nil {
			return err
		}
		fmt.Println(s.Value)
		return nil
	}
	list, err := app.Settings(ctx)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(os.Stderr, app.Name, "has no settings")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, s := range list {
		fmt.Fprintf(w, "%s\t%s\t%s (%s)\n", s.Name, s.Value, s.Description, strings.Join(s.Values, ", ")) //nolint:errcheck // reported by Flush
	}
	return w.Flush()
}

func renderCommand(ctx context.Context, args []string) error {
	flags, dir := newFlags("render", "FILE")
	out := flags.String("o", "", "output file (default is named after FILE in the current directory)")
	contentType := flags.String("type", "", "content type (default is found from the file extension)")
	thumbnail := flags.Int("thumbnail", 0, "render a thumbnail for this size in pixels instead of a preview (the result can be up to twice as large)")
	var settings []string
	flags.Func("set", "use `NAME=VALUE` for a setting of a preview (can be repeated)", func(s string) error {
		settings = append(settings, s)
		return nil
	})
	parse(flags, args, 1, 1)
	b, err := bundle.NewBuilder(*dir, os.Stderr)
	if err != nil {
		return err
	}
	return b.Render(ctx, flags.Arg(0), *contentType, *thumbnail, *out, settings)
}

func doctorCommand(ctx context.Context, args []string) error {
	flags, dir := newFlags("doctor", "[FILE]")
	parse(flags, args, 0, 1)
	b, err := bundle.NewBuilder(*dir, os.Stderr)
	if err != nil {
		return err
	}
	problems, err := b.Doctor(ctx, os.Stdout, flags.Arg(0))
	if err != nil {
		return err
	}
	if problems != 0 {
		return fmt.Errorf("problems found: %d", problems)
	}
	return nil
}
