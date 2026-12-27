package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/helper/floor"
	"github.com/iRavenIO/preen/core/memory"
	rootengine "github.com/iRavenIO/preen/core/root"
)

func init() { commands = append(commands, newRootCmd) }

// rootNothingDeleted is said in the help of every action.
const rootNothingDeleted = "No file of yours or of an app is ever deleted: a file or folder is only renamed into your Trash, on the same volume."

func newRootCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "root",
		Short: "Work that needs an administrator, one named action at a time",
		Long: "The actions that need root, each of a fixed kind. None takes a command or a free path, and every\n" +
			"argument is checked again by the root engine itself. Run them with sudo; the engine then acts for\n" +
			"the user that ran sudo. " + rootNothingDeleted + "\n\n" +
			"  sudo preen root free                          empty the file cache (the same as sudo preen memory free)\n" +
			"  sudo preen root remove-system-file ID PATH    move one file an app left under /Library to your Trash\n" +
			"  sudo preen root stop-daemon ID LABEL          stop one launch daemon of an app\n" +
			"  sudo preen root disable-daemon LABEL          keep one launch daemon off, also after a restart\n" +
			"  sudo preen root enable-daemon LABEL           switch that daemon on again and load it\n\n" +
			"  sudo preen root scan [module...]              list what is in the system's own places (read only)\n" +
			"  sudo preen root clean [module...]             move system items to your Trash (a dry run unless --apply)\n" +
			"  sudo preen root moves                         list what was moved for you, and what can be done with it\n" +
			"  sudo preen root restore ID                    put one move back where it came from (--apply to do it)\n" +
			"  sudo preen root finish ID                     finish handing over a move that stopped (--apply to do it)\n" +
			"  sudo preen root forget-helper-floor           let an older build of the root helper run again\n\n" +
			"free, remove-system-file, stop-daemon, disable-daemon, enable-daemon and forget-helper-floor have --dry-run: it makes every check, says what it would do, and changes nothing. A dry run\n" +
			"needs no root.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprint(a.stderr, cmd.UsageString())
			return &exitCode{exitUsage, nil}
		},
	}
	cmd.AddCommand(a.newRootFreeCmd(), a.newRootRemoveCmd(), a.newRootStopCmd(), a.newRootDisableCmd(), a.newRootEnableCmd(),
		a.newRootScanCmd(), a.newRootCleanCmd(), a.newRootMovesCmd(), a.newRootRestoreCmd(), a.newRootFinishCmd(), a.newRootForgetFloorCmd())
	return cmd
}

// exactArgs wants n arguments and calls anything else a usage error.
func exactArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) != n {
			return usageErr("%q takes exactly %d arguments", cmd.CommandPath(), n)
		}
		return nil
	}
}

// needsSudo is the usage error of an action that was started without root and
// without --dry-run. Nothing was done.
func needsSudo(cmd *cobra.Command, line string) error {
	return &exitCode{exitUsage, fmt.Errorf("%s needs root: run sudo %s; nothing was done", cmd.CommandPath(), line)}
}

// rootStart opens the engine's log for a real run. A dry run opens nothing:
// it must not even create the log folder.
func rootStart(dry bool) (rootengine.Logger, string, error) {
	if dry {
		return nil, "", nil
	}
	l, err := rootengine.OpenRootLog()
	if err != nil {
		return nil, "", fmt.Errorf("cannot open the operations log, so nothing was done: %w", err)
	}
	return l, l.LogPath(), nil
}

// rootErr is the error a command ends with: a log failure that comes with a
// result is not one, the outcome is printed with its note.
func rootErr(err error, res rootengine.Result) error {
	if err == nil || (errors.Is(err, rootengine.ErrLog) && res.State != "") || (errors.Is(err, memory.ErrLog) && res.State != "") {
		return nil
	}
	return err
}

// printRootEnd says where the lines of a real run are, and that they are the
// administrator's.
func (a *app) printRootEnd(logPath string) {
	if logPath == "" {
		return
	}
	fmt.Fprintf(a.stdout, "Recorded in %s.\nThis is the administrator's log, not yours: preen log run as yourself does not show it.\n", logPath)
}

// printRootResult prints the outcome of a file action and returns its exit.
func (a *app) printRootResult(res rootengine.Result, what string) error {
	w := a.stdout
	switch res.State {
	case rootengine.StateWould:
		fmt.Fprintln(w, "Dry run: every check passed. Nothing was changed. It would:")
		for _, s := range res.Steps {
			printLine(w, "  - %s", s)
		}
		return nil
	case rootengine.StateDone:
		switch res.Action {
		case rootengine.ActionStopDaemon:
			if res.Stopped {
				printLine(w, "The launch daemon %s was stopped.", res.Label)
			} else {
				printLine(w, "The launch daemon %s is not loaded, so there was nothing to stop.", res.Label)
			}
		case rootengine.ActionDisableDaemon, rootengine.ActionEnableDaemon:
			printLine(w, "The launch daemon %s: %s.", res.Label, res.Detail)
			if res.Enabled != "" || res.Loaded != "" {
				printLine(w, "Read from launchd afterwards: switched %s, loaded %s.", res.Enabled, res.Loaded)
			}
		default:
			printLine(w, "%s was moved to your Trash: %s", res.Path, res.TrashedTo)
			if res.Stopped {
				printLine(w, "The launch daemon %s was stopped first.", res.Label)
			}
			if res.Detail != "" {
				printLine(w, "%s", res.Detail+".")
			}
			fmt.Fprintln(w, "It cannot be put back from the Trash with Put Back; the log has the place it came from. "+rootNothingDeleted)
		}
		return nil
	case rootengine.StateRefused:
		printLine(w, "%s was refused (%s): %s", what, res.Reason, res.Detail)
		fmt.Fprintln(w, "Nothing was changed.")
	default:
		printLine(w, "%s failed (%s): %s", what, res.Reason, res.Detail)
		if res.TrashedTo != "" {
			printLine(w, "The item is in your Trash: %s", res.TrashedTo)
		}
	}
	return &exitCode{exitFailed, nil}
}

func (a *app) newRootFreeCmd() *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use:   "free",
		Short: "Empty the file cache (needs root)",
		Long: "Empty the system's file cache with /usr/sbin/purge, as sudo preen memory free does, and show the free\n" +
			"memory and the cached files before and after. The effect is temporary. With --dry-run it only says\n" +
			"what it would do. " + rootNothingDeleted,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !dry && !a.isRoot() {
				return needsSudo(cmd, "preen root free")
			}
			log, path, err := rootStart(dry)
			if err != nil {
				return err
			}
			res, err := rootengine.Free(a.context(), log, rootengine.Options{DryRun: dry})
			if err := rootErr(err, res); err != nil {
				return err
			}
			if res.State == rootengine.StateWould {
				return a.printRootResult(res, "emptying the file cache")
			}
			var perr error
			if res.Free != nil && res.Free.State != "" {
				perr = a.printFreeResult(*res.Free)
			} else {
				perr = a.printRootResult(res, "emptying the file cache")
			}
			a.printRootEnd(path)
			return perr
		},
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, "make every check and say what would happen; change nothing")
	return cmd
}

func (a *app) newRootRemoveCmd() *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use:   "remove-system-file ID PATH",
		Short: "Move one file an app left under /Library to your Trash (needs root)",
		Long: "Move one file or folder that the app with the bundle id ID left behind to your Trash. PATH must be exactly\n" +
			"one entry of one of these folders, named by ID:\n" +
			"  /Library/LaunchDaemons          ID.plist, or ID.MORE.plist when the plist's Label is its file name\n" +
			"  /Library/LaunchAgents           ID.plist\n" +
			"  /Library/PrivilegedHelperTools  ID, or ID.MORE\n" +
			"  /Library/Application Support    ID\n\n" +
			"ID has at least three parts, is not Apple's or a shared id, and no installed app has it: this is for\n" +
			"an app that is already gone. Preen builds the list of installed apps itself and asks Launch Services. It also\n" +
			"refuses while a program that a plist names is still there, while a launch daemon uses the helper, or while\n" +
			"anything in the support folder changed in the last 30 days.\n" +
			"A launch daemon is stopped first if it is loaded. " + rootNothingDeleted + " The Trash has no Put Back for it;\n" +
			"the log keeps the place it came from. Run it as sudo preen root remove-system-file ID PATH.\n" +
			"With --dry-run it makes every check and changes nothing; it needs no root.",
		Args: exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !dry && !a.isRoot() {
				return needsSudo(cmd, visible("preen root remove-system-file "+shellWord(args[0])+" "+shellWord(args[1])))
			}
			log, path, err := rootStart(dry)
			if err != nil {
				return err
			}
			res, err := rootengine.RemoveSystemFile(a.context(), log, args[0], args[1], rootengine.Options{DryRun: dry})
			if err := rootErr(err, res); err != nil {
				return err
			}
			perr := a.printRootResult(res, "moving "+visible(args[1]))
			a.printRootEnd(path)
			return perr
		},
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, "make every check and say what would happen; change nothing")
	return cmd
}

func (a *app) newRootStopCmd() *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use:   "stop-daemon ID LABEL",
		Short: "Stop one launch daemon of an app (needs root)",
		Long: "Stop the launch daemon LABEL of the app with the bundle id ID, with launchctl bootout system/LABEL. LABEL\n" +
			"must be the Label of a plist in /Library/LaunchDaemons that passes every check of remove-system-file for\n" +
			"ID, so this is for an app that is already gone. Nothing is removed. Run it as sudo preen root stop-daemon ID\n" +
			"LABEL. With --dry-run it makes every check and changes nothing; it needs no root.",
		Args: exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !dry && !a.isRoot() {
				return needsSudo(cmd, visible("preen root stop-daemon "+shellWord(args[0])+" "+shellWord(args[1])))
			}
			log, path, err := rootStart(dry)
			if err != nil {
				return err
			}
			res, err := rootengine.StopDaemon(a.context(), log, args[0], args[1], rootengine.Options{DryRun: dry})
			if err := rootErr(err, res); err != nil {
				return err
			}
			perr := a.printRootResult(res, "stopping "+visible(args[1]))
			a.printRootEnd(path)
			return perr
		},
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, "make every check and say what would happen; change nothing")
	return cmd
}

func (a *app) newRootDisableCmd() *cobra.Command {
	return a.newRootSwitchCmd("disable-daemon", "Keep one launch daemon off, also after a restart (needs root)",
		"Switch the launch daemon LABEL off with launchctl disable system/LABEL, then stop it with launchctl bootout\n"+
			"system/LABEL when it is loaded from its plist. Disable keeps the daemon off after a restart until you run\n"+
			"Enable. The plist must be /Library/LaunchDaemons/LABEL.plist, owned by root and closed to the group and to\n"+
			"others, in a folder that only root can write, with the Label LABEL. Preen refuses Apple's daemons, its own,\n"+
			"those of protected apps (password managers, VPNs, security tools), and those whose program is in a folder\n"+
			"of macOS (an interpreter such as sh or python is judged by its script). It also refuses a daemon whose\n"+
			"program or script it cannot find out, such as sh -c with a command line, and one that carries this\n"+
			"session, the engine or a program above it. It builds the list of installed\n"+
			"apps itself, and refuses when that list is not complete. Nothing is removed. Run it as sudo preen root\n"+
			"disable-daemon LABEL. With --dry-run it makes every check and changes nothing; it needs no root.",
		"disabling", rootengine.DisableDaemon)
}

func (a *app) newRootEnableCmd() *cobra.Command {
	return a.newRootSwitchCmd("enable-daemon", "Switch a disabled launch daemon on again (needs root)",
		"Take the override of Disable away with launchctl enable system/LABEL, then load the plist with launchctl\n"+
			"bootstrap system /Library/LaunchDaemons/LABEL.plist when the daemon is not loaded. The checks are those of\n"+
			"disable-daemon. Run it as sudo preen root enable-daemon LABEL. With --dry-run it makes every check and\n"+
			"changes nothing; it needs no root. It also refuses a program that another user could replace: the program\n"+
			"must be owned by root and closed to the group and to others, and so must its folder.",
		"enabling", rootengine.EnableDaemon)
}

// newRootSwitchCmd is the command of disable-daemon and of enable-daemon: one
// label, the checks of the root engine, and the state read again.
func (a *app) newRootSwitchCmd(name, short, long, what string,
	act func(ctx context.Context, log rootengine.Logger, label string, o rootengine.Options) (rootengine.Result, error)) *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use:   name + " LABEL",
		Short: short,
		Long:  long,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !dry && !a.isRoot() {
				return needsSudo(cmd, "preen root "+name+" "+shellWord(args[0]))
			}
			log, path, err := rootStart(dry)
			if err != nil {
				return err
			}
			res, err := act(a.context(), log, args[0], rootengine.Options{DryRun: dry})
			if err := rootErr(err, res); err != nil {
				return err
			}
			perr := a.printRootResult(res, what+" "+visible(args[0]))
			a.printRootEnd(path)
			return perr
		},
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, "make every check and say what would happen; change nothing")
	return cmd
}

// shellWord quotes an argument for the line that tells the person what to run.
func shellWord(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`!*?[]{}()<>|&;#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// openRootLogDir opens root's log folder at its fixed place (the one the helper
// uses) and returns its path. Never a path from a flag or the environment.
func openRootLogDir() (string, error) {
	l, err := rootengine.OpenRootLog()
	if err != nil {
		return "", err
	}
	return l.Dir(), nil
}

func (a *app) newRootForgetFloorCmd() *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use:   "forget-helper-floor",
		Short: "Let an older build of the root helper run again (needs root)",
		Long: "The root helper keeps the highest build it has run in a file in root's log folder, and a helper below\n" +
			"that build refuses to work. This removes the file, so that you can go back to an older build on purpose.\n" +
			"Only an administrator can do it, here and nowhere else: the helper refuses it. The next helper that\n" +
			"starts writes its own build as the new floor. Run it as sudo preen root forget-helper-floor. With\n" +
			"--dry-run it says what it would do and changes nothing; it needs no root.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			w := a.stdout
			if dry {
				// Only root can look into root's log folder.
				would := "it would remove the root helper's floor file from root's log folder, if there is one."
				if a.isRoot() {
					dir, err := a.rootLogDir()
					if err != nil {
						return fmt.Errorf("cannot open root's log folder: %w", err)
					}
					_, err = os.Lstat(filepath.Join(dir, floor.File))
					switch {
					case errors.Is(err, os.ErrNotExist):
						would = "there is no such record, so there is nothing to remove."
					case err != nil:
						return fmt.Errorf("cannot look for the floor file: %w", err)
					default:
						would = "it would remove the root helper's floor file from root's log folder."
					}
				}
				fmt.Fprintln(w, "Dry run: "+would+" Nothing was changed.")
				return nil
			}
			if !a.isRoot() {
				return needsSudo(cmd, "preen root forget-helper-floor")
			}
			dir, err := a.rootLogDir()
			if err != nil {
				return fmt.Errorf("cannot open root's log folder, so nothing was done: %w", err)
			}
			build, berr := floor.Of(dir)
			removed, err := floor.Forget(dir)
			switch {
			case err != nil:
				return fmt.Errorf("the floor file was not removed: %w", err)
			case !removed:
				fmt.Fprintln(w, "There was no floor file, so nothing was removed.")
			case berr != nil:
				fmt.Fprintln(w, "Removed the floor file (its content could not be read). An older build of the root helper may run again.")
			default:
				fmt.Fprintf(w, "Removed the floor file (build %08d). An older build of the root helper may run again.\n", build)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, "say what would happen; change nothing")
	return cmd
}
