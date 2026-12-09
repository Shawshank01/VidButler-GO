//go:build !darwin

package media

func platformToolPaths() []string {
	return []string{
		"/usr/local/bin", "/usr/local/sbin", "/usr/bin", "/bin", "/usr/sbin", "/sbin",
		"/snap/bin", "/var/lib/flatpak/exports/bin", "/nix/var/nix/profiles/default/bin", "/run/current-system/sw/bin",
	}
}
