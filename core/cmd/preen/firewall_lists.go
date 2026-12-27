package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/firewall"
)

// fwListsDir is the helper's folder of the person's own lists.
func fwListsDir() string { return filepath.Join(filepath.Dir(fwFile), "lists") }

// fwReadList reads the file of an import: a regular file, never through a
// link, at most firewall.MaxListFile bytes, with at least one name.
func fwReadList(path string) (firewall.ListRead, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return firewall.ListRead{}, usageErr("the list file is a link; nothing was changed")
	}
	if err != nil {
		return firewall.ListRead{}, usageErr("the list file cannot be opened; nothing was changed")
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return firewall.ListRead{}, usageErr("the list file is not a plain file; nothing was changed")
	}
	if fi.Size() > firewall.MaxListFile {
		return firewall.ListRead{}, usageErr("%s; nothing was changed", firewall.ErrListFileTooLarge)
	}
	got, err := firewall.ParseListFileDetail(f)
	if err != nil {
		return firewall.ListRead{}, usageErr("%s; nothing was changed", err)
	}
	if len(got.Names) == 0 {
		return firewall.ListRead{}, usageErr("the file holds no name; nothing was changed")
	}
	return got, nil
}

// importedLine says what an import took and skipped, with up to five examples
// of the names that could not be read.
func importedLine(head string, r firewall.ListRead) string {
	s := fmt.Sprintf("%s %s names, %s lines skipped.", head, groupDigits(len(r.Names)), groupDigits(r.Skipped))
	if r.Unreadable > 0 {
		s += " " + skippedNamesLine(r.Unreadable, r.Examples)
	}
	return s
}

func fwListError(id string, err error) error {
	if errors.Is(err, firewall.ErrNoList) {
		return usageErr("no list has the id %s; nothing was changed", strconv.Quote(id))
	}
	if strings.HasPrefix(err.Error(), "firewall: ") && !errors.Is(err, firewall.ErrSave) && !errors.Is(err, firewall.ErrLoad) {
		return usageErr("%s; nothing was changed", strings.TrimPrefix(err.Error(), "firewall: "))
	}
	return &exitCode{exitFailed, err}
}

func (a *app) newFwListImportCmd() *cobra.Command {
	var apply bool
	var name, action string
	cmd := &cobra.Command{
		Use:   "import FILE",
		Short: "Add your own list from a file (needs root; a dry run unless --apply)",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.isRoot() {
				return needsSudo(cmd, "preen firewall list import "+shellWord(args[0]))
			}
			if name == "" {
				name = strings.TrimSuffix(filepath.Base(args[0]), filepath.Ext(args[0]))
			}
			got, err := fwReadList(args[0])
			if err != nil {
				return err
			}
			if !apply {
				if err := firewall.CheckNewList(fwListsDir(), name, action, got.Names); err != nil {
					return fwListError(name, err)
				}
				fmt.Fprintln(a.stdout, importedLine(fmt.Sprintf("Would add the %s list %s:", action, strconv.Quote(name)), got))
				fmt.Fprintln(a.stdout, fwNothingChanged)
				return nil
			}
			id, err := firewall.AddListFile(fwFile, fwListsDir(), name, action, got.Names)
			if err != nil {
				return fwListError(name, err)
			}
			a.fwAfterSave(importedLine("Added "+id+":", got), id, false)
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "add the list")
	cmd.Flags().StringVar(&name, "name", "", "the name of the list (the file's name when empty)")
	cmd.Flags().StringVar(&action, "action", firewall.ListBlock, "block or allow")
	return cmd
}

func (a *app) newFwListRemoveCmd() *cobra.Command {
	var apply bool
	cmd := &cobra.Command{
		Use:   "remove ID",
		Short: "Remove your own list (needs root; a dry run unless --apply)",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if !a.isRoot() {
				return needsSudo(cmd, "preen firewall list remove "+shellWord(id))
			}
			if !apply {
				own, _ := firewall.OwnLists(fwListsDir())
				for _, l := range own {
					if l.ID == id {
						fmt.Fprintf(a.stdout, "Would remove the %s list %s (%s names).\n%s\n",
							l.Action, strconv.Quote(l.Name), groupDigits(len(l.Domains)), fwNothingChanged)
						return nil
					}
				}
				if !firewall.IsUserListID(id) {
					return usageErr("only your own lists can be removed; nothing was changed")
				}
				return fwListError(id, firewall.ErrNoList)
			}
			if err := firewall.RemoveListFile(fwFile, fwListsDir(), id); err != nil {
				return fwListError(id, err)
			}
			a.fwAfterSave("Removed "+id+".", id, false)
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "remove the list")
	return cmd
}

func (a *app) newFwListSwitchCmd(on bool) *cobra.Command {
	word := "off"
	if on {
		word = "on"
	}
	var apply bool
	cmd := &cobra.Command{
		Use:   word + " ID",
		Short: "Turn one list " + word + " (needs root; a dry run unless --apply)",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if !a.isRoot() {
				return needsSudo(cmd, "preen firewall list "+word+" "+shellWord(id))
			}
			if !apply {
				if err := firewall.CheckListID(fwListsDir(), id); err != nil {
					return fwListError(id, err)
				}
				fmt.Fprintf(a.stdout, "Would turn the list %s %s.\n%s\n", id, word, fwNothingChanged)
				return nil
			}
			if err := firewall.SetListFile(fwFile, fwListsDir(), id, on); err != nil {
				return fwListError(id, err)
			}
			a.fwAfterSave("The list "+id+" is "+word+".", id, false)
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "turn the list "+word)
	return cmd
}

// ownListLine is one of the person's own lists in one line.
func ownListLine(st firewall.State, l firewall.UserList) string {
	word := "off"
	if st.ListOn(l.ID) {
		word = "on"
	}
	return fmt.Sprintf("%s (your %s list %s): %s, %s names",
		l.ID, l.Action, strconv.Quote(l.Name), word, groupDigits(len(l.Domains)))
}

func (a *app) newFwListShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show every list, your own too (needs root)",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.isRoot() {
				return needsSudo(cmd, "preen firewall list show")
			}
			st, err := fwLoad()
			if err != nil {
				return err
			}
			for _, l := range a.fwLists(st) {
				printLine(a.stdout, "%s", listLine(l))
			}
			own, problem := firewall.OwnLists(fwListsDir())
			for _, l := range own {
				printLine(a.stdout, "%s", ownListLine(st, l))
			}
			if problem != "" {
				printLine(a.stdout, "%s", problem)
			}
			return nil
		},
	}
}
