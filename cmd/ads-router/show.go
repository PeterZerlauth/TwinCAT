package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// showConfigPath resolves the config file for -show
// without creating anything: ./config.json when present,
// else the per-user config path (which may not exist).
func showConfigPath() string {
	if _, err := os.Stat(configFileName); err == nil {
		return configFileName
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return configFileName
	}
	return filepath.Join(dir, userConfigDirName, configFileName)
}

// printConfigShow writes the current configuration to w:
// the config file contents when the file exists, else a
// zero-config note followed by the annotated schema.
func printConfigShow(w io.Writer, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			_, _ = fmt.Fprintf(w, "ads-router: no config file at %s\n", path)
			_, _ = fmt.Fprintln(w, "  (zero-config defaults apply; the schema follows)")
			_, _ = fmt.Fprintln(w)
			printConfigSchema(w)
			return nil
		}
		return err
	}
	_, _ = fmt.Fprintf(w, "ads-router: config %s\n", path)
	_, _ = w.Write(data)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		_, _ = fmt.Fprintln(w)
	}
	return nil
}
