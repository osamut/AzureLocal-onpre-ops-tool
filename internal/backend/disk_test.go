package backend

import "testing"

func TestDiskSpecValidate(t *testing.T) {
	ok := []DiskSpec{{SizeGB: 10}, {SizeGB: 10, Name: "data01", Path: `C:\ClusterStorage\Volume1\vm1`}, {SizeGB: 1, Name: "d.vhdx", Path: `C:\ClusterStorage\Volume1`}}
	bad := []DiskSpec{{SizeGB: 0}, {SizeGB: 10, Name: "a;b"}, {SizeGB: 10, Name: "../x"}, {SizeGB: 10, Path: `relative`}, {SizeGB: 10, Path: `C:\a\..\b`}, {SizeGB: 10, Path: `C:\ClusterStorage\Infrastructure_1\x`}, {SizeGB: 10, Path: `C:\a"; calc`}}
	for _, d := range ok {
		if err := d.Validate(); err != nil {
			t.Errorf("%+v: %v", d, err)
		}
	}
	for _, d := range bad {
		if d.Validate() == nil {
			t.Errorf("%+v should fail", d)
		}
	}
}
