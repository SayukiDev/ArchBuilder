package debconv

import "testing"

func TestVersion(t *testing.T) {
	for in, want := range map[string]string{
		"0.1.9-1":           "0.1.9-1",
		"1.2.3":             "1.2.3-1",
		"2:1.0-3":           "2:1.0-3",
		"1.0-2ubuntu1":      "1.0_2ubuntu1-1",
		"1.0~rc1-1":         "1.0_rc1-1",
		"1.0+git20260101-2": "1.0+git20260101-2",
		"1.0-beta-1.1":      "1.0_beta-1.1",
	} {
		if got, err := Version(in); err != nil || got != want {
			t.Errorf("Version(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "x:1.0", "1:"} {
		if got, err := Version(in); err == nil {
			t.Errorf("Version(%q) = %q, want error", in, got)
		}
	}
}

func TestRemap(t *testing.T) {
	for in, want := range map[string]string{
		"./":                                   "",
		"./usr/bin/app":                        "usr/bin/app",
		"./bin/app":                            "usr/bin/app",
		"./sbin/app":                           "usr/bin/app",
		"./usr/sbin/app":                       "usr/bin/app",
		"./lib/systemd/system/a.service":       "usr/lib/systemd/system/a.service",
		"./lib64/ld.so":                        "usr/lib/ld.so",
		"./usr/lib/x86_64-linux-gnu/":          "usr/lib",
		"./usr/lib/x86_64-linux-gnu/libfoo.so": "usr/lib/libfoo.so",
		"./lib/aarch64-linux-gnu/libfoo.so":    "usr/lib/libfoo.so",
		"./usr/lib/arm-linux-gnueabihf/x.so":   "usr/lib/x.so",
		"./usr/lib/app/plugin.so":              "usr/lib/app/plugin.so",
		"./etc/app.conf":                       "etc/app.conf",
		"./opt/app/bin/app":                    "opt/app/bin/app",
		"../../etc/passwd":                     "etc/passwd",
	} {
		if got := Remap(in); got != want {
			t.Errorf("Remap(%q) = %q, want %q", in, got, want)
		}
	}
}
