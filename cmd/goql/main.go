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
	"strings"

	"samuelks.com/quicklook/internal/bundle"
)

const usage = `Usage: goql <command> [flags] [arguments]

Run it in the directory with the main package and quicklook.json, or use -C.

Commands:
  init       create a manifest, main.go, and go.mod
  build      build and sign the app
  install    build the app, or a published one, and install it in ~/Applications
  uninstall  remove the installed app
  render     run a handler on a file without Quick Look and save the result
  doctor     find out why Quick Look doesn't use the extensions

Use "goql <command> -h" for the flags of a command.
`

var commands = map[string]func(context.Context, []string) error{
	"init":      initCommand,
	"build":     buildCommand,
	"install":   installCommand,
	"uninstall": uninstallCommand,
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

// newFlags returns the flags for a command and the value of -C.
func newFlags(command, args string) (*flag.FlagSet, *string) {
	flags := flag.NewFlagSet(command, flag.ExitOnError)
	flags.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: goql %s [flags] %s\n", command, args)
		flags.PrintDefaults()
	}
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
		if b, cleanup, err = bundle.Fetch(ctx, pkg, os.Stderr); err == nil {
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
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if answer = strings.ToLower(strings.TrimSpace(answer)); answer != "y" && answer != "yes" {
		return errors.New("not installed")
	}
	return nil
}

func uninstallCommand(ctx context.Context, args []string) error {
	flags, dir := newFlags("uninstall", "")
	parse(flags, args, 0, 0)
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

func renderCommand(ctx context.Context, args []string) error {
	flags, dir := newFlags("render", "FILE")
	out := flags.String("o", "", "output file (default is named after FILE in the current directory)")
	contentType := flags.String("type", "", "content type (default is found from the file extension)")
	thumbnail := flags.Int("thumbnail", 0, "render a thumbnail for this size in pixels instead of a preview (the result can be up to twice as large)")
	parse(flags, args, 1, 1)
	b, err := bundle.NewBuilder(*dir, os.Stderr)
	if err != nil {
		return err
	}
	return b.Render(ctx, flags.Arg(0), *contentType, *thumbnail, *out)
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
