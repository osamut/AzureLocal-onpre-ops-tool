package backend

import (
	"net"
	"regexp"
	"strings"
)

// VMSpec describes a new generation 2 VM that is created on Node and added to the cluster.
type VMSpec struct {
	Name      string `json:"name"`
	Node      string `json:"node"`
	CPUCount  int    `json:"cpuCount"`
	MemoryMB  int64  `json:"memoryMB"`
	DiskGB    int64  `json:"diskGB"`
	Switch    string `json:"switch"` // empty = first virtual switch on the node
	VLANID    int    `json:"vlanId"` // 0 = untagged
	Path      string `json:"path"`   // empty = first Cluster Shared Volume
	ISO       string `json:"iso"`    // optional ISO path visible to the node
	Start     bool   `json:"start"`  // start after creation
	VNet      string `json:"vnet"`   // optional SDN virtual network to connect to
	VSubnet   string `json:"vsubnet"`
	IP        string `json:"ipAddress"` // optional static IP inside VSubnet
	Overwrite bool   `json:"overwrite"` // delete a leftover <path>\<name> folder before creating
	// DiskSource is DiskNew (default), DiskExisting or DiskImage; DiskPath is used by the last two.
	DiskSource string `json:"diskSource"`
	DiskPath   string `json:"diskPath"`
}

var vmNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$`)

func (s VMSpec) Validate() error {
	if !vmNamePattern.MatchString(s.Name) {
		return badRequest("invalid VM name (letters, digits, space . _ -)")
	}
	if !nodePattern.MatchString(s.Node) {
		return badRequest("node is required")
	}
	if s.CPUCount < 1 || s.CPUCount > 64 {
		return badRequest("vCPU must be 1-64")
	}
	if s.MemoryMB < 256 || s.MemoryMB > 4*1024*1024 {
		return badRequest("memory must be 256 MB - 4 TB")
	}
	if strings.EqualFold(s.Name, ImageDirName) {
		return badRequest("%s is reserved for the image folder", ImageDirName)
	}
	switch s.DiskSource {
	case "", DiskNew:
		if s.DiskGB < 1 || s.DiskGB > 65536 {
			return badRequest("disk must be 1-65536 GB")
		}
	case DiskExisting:
		if err := checkExistingDisk(s.DiskPath); err != nil {
			return err
		}
	case DiskImage:
		if err := CheckImagePath(s.DiskPath); err != nil {
			return err
		}
	default:
		return badRequest("unknown disk source")
	}
	if s.VLANID < 0 || s.VLANID > 4094 {
		return badRequest("VLAN ID must be 0-4094")
	}
	for _, v := range []string{s.Switch, s.Path, s.ISO} {
		if strings.ContainsAny(v, "\r\n\x00") {
			return badRequest("invalid characters in switch/path/iso")
		}
	}
	if err := CheckClusterPath(s.Path); err != nil {
		return err
	}
	if s.ISO != "" {
		if err := CheckClusterPath(s.ISO); err != nil || !strings.HasSuffix(strings.ToLower(s.ISO), ".iso") {
			return badRequest("ISO must be an .iso file under %s", BrowseRoot)
		}
	}
	if s.VNet != "" {
		if !idPattern.MatchString(s.VNet) || !idPattern.MatchString(s.VSubnet) {
			return badRequest("virtual network and subnet are required")
		}
		if s.VLANID != 0 {
			return badRequest("VLAN ID cannot be combined with a virtual network")
		}
		if s.IP != "" && net.ParseIP(s.IP) == nil {
			return badRequest("invalid IP address")
		}
	}
	return nil
}
