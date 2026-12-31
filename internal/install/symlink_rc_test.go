package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isLink(t *testing.T, path string) bool {
	t.Helper()
	st, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode()&os.ModeSymlink != 0
}

// A symlinked rc file stays a link: install and uninstall edit the target and keep its
// mode (spec 052 AC10).
func TestSymlinkedRCStaysLinked(t *testing.T) {
	f := newFake(t, "linux")
	target := f.write("dotfiles/zshrc", "export A=1\n")
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	rc := filepath.Join(f.env.Home, ".zshrc")
	if err := os.Symlink(target, rc); err != nil {
		t.Fatal(err)
	}
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	if !isLink(t, rc) {
		t.Fatal("install replaced the link with a plain file")
	}
	if got := f.read("dotfiles/zshrc"); !strings.Contains(got, markBegin) {
		t.Fatalf("target has no block:\n%s", got)
	}
	if st, _ := os.Stat(target); st.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v, want 0640", st.Mode().Perm())
	}
	if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("uninstall exit %d\n%s", code, f.out)
	}
	if !isLink(t, rc) {
		t.Fatal("uninstall replaced the link with a plain file")
	}
	if got := f.read("dotfiles/zshrc"); got != "export A=1\n" {
		t.Fatalf("target after uninstall:\n%s", got)
	}
}

// Replacing a hand-written function also writes through the link; the .bak sits beside
// the link, outside the dotfiles folder, and uninstall removes it.
func TestSymlinkedRCBackupBesideLink(t *testing.T) {
	const mine = "# llm-gateway: mine\nclaude() {\n  echo mine\n}\n"
	f := newFake(t, "linux")
	target := f.write("dotfiles/zshrc", mine)
	rc := filepath.Join(f.env.Home, ".zshrc")
	if err := os.Symlink(target, rc); err != nil {
		t.Fatal(err)
	}
	f.answer("forever", "y", "y")
	if code := f.install(InstallOptions{}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	if !isLink(t, rc) || f.read(".zshrc.bak") != mine {
		t.Fatal("link replaced or .bak missing beside the link")
	}
	if _, err := os.Stat(target + ".bak"); err == nil {
		t.Fatal(".bak written into the dotfiles folder")
	}
	if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("uninstall exit %d\n%s", code, f.out)
	}
	if !isLink(t, rc) || f.read("dotfiles/zshrc") != mine {
		t.Fatalf("not restored through the link:\n%s", f.read("dotfiles/zshrc"))
	}
	if _, err := os.Lstat(rc + ".bak"); err == nil {
		t.Fatal(".bak left behind")
	}
}

// A dangling link is refused with a reason and left untouched (spec 052 E11).
func TestDanglingRCLinkRefused(t *testing.T) {
	f := newFake(t, "linux")
	rc := filepath.Join(f.env.Home, ".zshrc")
	gone := filepath.Join(f.env.Home, "dotfiles", "missing")
	if err := os.Symlink(gone, rc); err != nil {
		t.Fatal(err)
	}
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "link to a file that does not exist")
	if !isLink(t, rc) {
		t.Fatal("link replaced")
	}
	if got, _ := os.Readlink(rc); got != gone {
		t.Fatalf("link now points at %s", got)
	}
	if _, err := os.Stat(gone); err == nil {
		t.Fatal("target created")
	}
	if _, err := os.Stat(f.paths().Settings); err != nil {
		t.Fatalf("the rest of the install stopped: %v", err)
	}
}

// A chain of links: the last target is edited and every link stays (spec 052 E12).
func TestChainedRCLinksEditLastTarget(t *testing.T) {
	f := newFake(t, "linux")
	target := f.write("dotfiles/zshrc", "export A=1\n")
	mid := filepath.Join(f.env.Home, "dotfiles", "mid")
	rc := filepath.Join(f.env.Home, ".zshrc")
	if err := os.Symlink(target, mid); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mid, rc); err != nil {
		t.Fatal(err)
	}
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	if !isLink(t, rc) || !isLink(t, mid) || isLink(t, target) {
		t.Fatal("link structure changed")
	}
	if !strings.Contains(f.read("dotfiles/zshrc"), markBegin) {
		t.Fatal("last target has no block")
	}
}

// A stow-style relative link keeps its relative target, and the plan names the file it
// points to.
func TestRelativeRCLinkStaysRelative(t *testing.T) {
	f := newFake(t, "linux")
	f.write("dotfiles/zsh/.zshrc", "export A=1\n")
	rc := filepath.Join(f.env.Home, ".zshrc")
	rel := filepath.Join("dotfiles", "zsh", ".zshrc")
	if err := os.Symlink(rel, rc); err != nil {
		t.Fatal(err)
	}
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "~/.zshrc (→ ~/dotfiles/zsh/.zshrc)")
	if got, _ := os.Readlink(rc); got != rel {
		t.Fatalf("link now %q, want %q", got, rel)
	}
	if !strings.Contains(f.read("dotfiles/zsh/.zshrc"), markBegin) {
		t.Fatal("target has no block")
	}
}

// HOME itself reached through a link (macOS: /var is a link to /private/var, so a
// t.TempDir() HOME resolves under /private) still shows the resolved target with ~.
func TestRCLinkUnderLinkedHomeShowsTilde(t *testing.T) {
	f := newFake(t, "linux")
	realHome := f.env.Home
	f.write("dotfiles/zsh/.zshrc", "export A=1\n")
	home := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(realHome, home); err != nil {
		t.Fatal(err)
	}
	f.env.Home = home
	if err := os.Symlink(filepath.Join("dotfiles", "zsh", ".zshrc"), filepath.Join(home, ".zshrc")); err != nil {
		t.Fatal(err)
	}
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "~/.zshrc (→ ~/dotfiles/zsh/.zshrc)")
	if strings.Contains(f.out.String(), realHome) {
		t.Fatalf("output names the resolved home %s:\n%s", realHome, f.out)
	}
	f.out.Reset()
	if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("uninstall exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "~/.zshrc (→ ~/dotfiles/zsh/.zshrc)")
	if !isLink(t, filepath.Join(home, ".zshrc")) {
		t.Fatal("link replaced")
	}
}

// A link into a place install cannot write is refused up front, before any other file
// is written (not "permission denied" halfway through).
func TestReadOnlyRCLinkRefused(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	f := newFake(t, "linux")
	target := f.write("ro/zshrc", "export A=1\n")
	dir := filepath.Dir(target)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	rc := filepath.Join(f.env.Home, ".zshrc")
	if err := os.Symlink(target, rc); err != nil {
		t.Fatal(err)
	}
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "is a link into a read-only location")
	if !isLink(t, rc) || f.read("ro/zshrc") != "export A=1\n" {
		t.Fatal("link or target touched")
	}
}

// Install created the file; the user then moved it into stow and linked it. Uninstall
// empties the target and keeps the link instead of deleting the link.
func TestUninstallKeepsLinkOfCreatedRC(t *testing.T) {
	f := newFake(t, "linux")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	rc := filepath.Join(f.env.Home, ".zshrc")
	target := filepath.Join(f.env.Home, "dotfiles", "zshrc")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(rc, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, rc); err != nil {
		t.Fatal(err)
	}
	if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("uninstall exit %d\n%s", code, f.out)
	}
	if !isLink(t, rc) {
		t.Fatal("uninstall deleted the link")
	}
	if strings.Contains(f.read("dotfiles/zshrc"), markBegin) {
		t.Fatal("block left in the target")
	}
}

// Uninstall with a link that now dangles has nothing to edit and leaves it alone.
func TestUninstallDanglingRCLink(t *testing.T) {
	f := newFake(t, "linux")
	target := f.write("dotfiles/zshrc", "export A=1\n")
	rc := filepath.Join(f.env.Home, ".zshrc")
	if err := os.Symlink(target, rc); err != nil {
		t.Fatal(err)
	}
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("uninstall exit %d\n%s", code, f.out)
	}
	if !isLink(t, rc) {
		t.Fatal("link removed")
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatal("target recreated")
	}
}
