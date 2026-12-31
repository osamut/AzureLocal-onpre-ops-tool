package backend

import "testing"

func TestImageValidation(t *testing.T) {
	const image = `C:\ClusterStorage\UserStorage_1\hvcm-images\ws.vhdx`
	const disk = `C:\ClusterStorage\UserStorage_1\old\old.vhdx`
	base := VMSpec{Name: "a", Node: "n1", CPUCount: 1, MemoryMB: 512}
	for _, c := range []struct {
		source, path string
		ok           bool
	}{
		{DiskImage, image, true},
		{DiskImage, `C:\ClusterStorage\UserStorage_1\x.vhdx`, false},
		{DiskImage, `C:\ClusterStorage\UserStorage_1\hvcm-images\..\x.vhdx`, false},
		{DiskExisting, disk, true},
		{DiskImage, `C:\ClusterStorage\Infrastructure_1\a\x.vhdx`, false},
		{DiskExisting, `D:\x.vhdx`, false},
		{DiskExisting, `C:\ClusterStorage\UserStorage_1\old\old.vhd`, true},
		{DiskImage, `C:\ClusterStorage\UserStorage_1\hvcm-images\azure.VHD`, true},
		{DiskExisting, `C:\ClusterStorage\UserStorage_1\old\old.avhdx`, false},
		{DiskNew, "", false}, // no size
		{"other", disk, false},
	} {
		s := base
		s.DiskSource, s.DiskPath = c.source, c.path
		if err := s.Validate(); (err == nil) != c.ok {
			t.Errorf("%s %s: err=%v", c.source, c.path, err)
		}
	}
	for _, c := range []struct {
		spec ImageSpec
		ok   bool
	}{
		{ImageSpec{Name: "ws2025", Sysprepped: true}, true},
		{ImageSpec{Name: "ws2025", Folder: `C:\ClusterStorage\UserStorage_1\gold images`, GuestUser: "u", GuestPassword: "p"}, true},
		{ImageSpec{Name: "ubuntu", OS: OSLinux, Sysprepped: true}, true},
		{ImageSpec{Name: "ubuntu", OS: OSLinux, GuestUser: "u", GuestPassword: "p"}, false},
		{ImageSpec{Name: "ws2025"}, false},
		{ImageSpec{Name: `..\x`, Sysprepped: true}, false},
		{ImageSpec{Name: "x", Folder: `C:\ClusterStorage\Infrastructure_1\a`, Sysprepped: true}, false},
		{ImageSpec{Name: "x", Folder: `C:\ClusterStorage\UserStorage_1`, Sysprepped: true}, false},
	} {
		if err := c.spec.Validate(); (err == nil) != c.ok {
			t.Errorf("%+v: err=%v", c.spec, err)
		}
	}
}
