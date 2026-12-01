//go:build !unix

package spec

// Unix owner and mode bits do not apply here; the per-user cache directory
// (os.UserCacheDir) is protected by the platform's own access controls.
func checkPrivateDir(string) error { return nil }

func makePrivateDir(string) error { return nil }

func checkPrivateFile(string) error { return nil }
