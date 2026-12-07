package runtime

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LayoutRustDist marks a Rust standalone installer archive.
const LayoutRustDist = "rust-dist"

// mergeRustDist turns the folders of a Rust standalone installer (rustc, cargo, rust-std-*, and so
// on, listed in its components file) into one tree: bin/cargo, bin/rustc, lib/rustlib/{target}.
// rustc only finds its standard library when they sit in the same root. A component that was not
// unpacked, such as rust-docs, is skipped. The installer scripts are removed.
func mergeRustDist(root string) error {
	data, err := os.ReadFile(filepath.Join(root, "components"))
	if err != nil {
		return fmt.Errorf("the Rust archive has no components list")
	}
	for _, name := range strings.Fields(string(data)) {
		if name != filepath.Base(name) || name == "." || name == ".." {
			return fmt.Errorf("the Rust archive lists an unsafe component %q", name)
		}
		component := filepath.Join(root, name)
		info, err := os.Stat(component)
		if err != nil || !info.IsDir() {
			continue
		}
		if err := os.Remove(filepath.Join(component, "manifest.in")); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := moveTree(component, root); err != nil {
			return err
		}
		if err := os.RemoveAll(component); err != nil {
			return err
		}
	}
	for _, name := range []string{"components", "install.sh", "rust-installer-version"} {
		_ = os.Remove(filepath.Join(root, name))
	}
	return nil
}

// moveTree moves the contents of src into dst, creating folders and replacing files that exist.
func moveTree(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		from := filepath.Join(src, entry.Name())
		to := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			if err := os.MkdirAll(to, 0o755); err != nil {
				return err
			}
			if err := moveTree(from, to); err != nil {
				return err
			}
			continue
		}
		if err := os.Remove(to); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := os.Rename(from, to); err != nil {
			info, statErr := os.Stat(from)
			if statErr != nil {
				return statErr
			}
			if err := copyFile(from, to, info.Mode()); err != nil {
				return err
			}
		}
	}
	return nil
}
