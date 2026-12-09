package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

func restoreOperator(uid int, platform string) bool { return uid == 0 && platform == "linux" }

func restoreCLI(command string, args []string) error {
	if !restoreOperator(os.Geteuid(), runtime.GOOS) {
		return errors.New("restore commands require a privileged local Linux operator")
	}
	if len(args) != 3 {
		return errors.New("provide an absolute data directory, intended archive, and pre-restore archive path")
	}
	for _, path := range args {
		if !filepath.IsAbs(path) {
			return errors.New("restore paths must be absolute")
		}
	}
	key := os.Getenv("BACKUP_ENCRYPTION_KEY")
	if _, err := fernetKey(key); err != nil {
		return errors.New("provide the recovery key via BACKUP_ENCRYPTION_KEY")
	}
	reader := bufio.NewReader(os.Stdin)
	confirm := func(action string) bool {
		info, err := os.Stdin.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return false
		}
		fmt.Fprintf(os.Stderr, "%s. Type CONFIRM to continue: ", action)
		input, err := reader.ReadString('\n')
		return err == nil && input == "CONFIRM\n"
	}
	ctx := context.Background()
	dir := args[0]
	release, err := holdRuntime(ctx, dir)
	if err != nil {
		return err
	}
	defer release()
	incoming, err := readLimited(args[1], archiveLimit)
	if err != nil {
		return errors.New("intended archive could not be read; preserve any existing restore marker")
	}
	if command == "restore-start" {
		if !confirm("activate the requested restore") {
			return errors.New("restore cancelled")
		}
		schemas := map[string]string{"shop.sqlite3": pythonShopSchema, "admin.sqlite3": pythonAdminSchema}
		return runJournaledRestore(ctx, dir, key, string(incoming), args[2], schemas, nil, nil)
	}
	rollback, err := readLimited(args[2], archiveLimit)
	if err != nil {
		return errors.New("pre-restore archive could not be read; preserve the restore marker and locate the correct backup")
	}
	status, err := reconcileRestore(ctx, dir, key, string(incoming), string(rollback), command == "restore-recover", confirm)
	fmt.Fprintln(os.Stdout, status)
	return err
}
