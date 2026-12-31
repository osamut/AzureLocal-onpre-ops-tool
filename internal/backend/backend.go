// Package backend defines the remote-execution abstraction for Hyper-V clusters and SDN.
package backend

import (
	"context"
	"errors"
	"fmt"
)

type Node struct {
	Name  string `json:"name"`
	State string `json:"state"`
	// DrainStatus is the cluster drain state: NotInitiated, InProgress, Completed or Failed.
	DrainStatus string  `json:"drainStatus,omitempty"`
	CPUPercent  float64 `json:"cpuPercent"`
	MemTotalGB  float64 `json:"memTotalGB"`
	MemUsedGB   float64 `json:"memUsedGB"`
	// Cfg holds the host settings gathered with the list so the dialog opens without a remote call.
	Cfg *HostSettings `json:"cfg,omitempty"`
}

type VM struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Node     string `json:"node"`
	State    string `json:"state"`
	CPUCount int    `json:"cpuCount"`
	MemoryMB int64  `json:"memoryMB"`
	// Cfg holds the settings-dialog values gathered with the list so the dialog opens without a remote call.
	Cfg *VMCfg `json:"cfg,omitempty"`
}

type VMCfg struct {
	StartupMB     int    `json:"startupMB"`
	DynamicMemory bool   `json:"dynamicMemory"`
	MinMB         int    `json:"minMB"`
	MaxMB         int    `json:"maxMB"`
	Notes         string `json:"notes"`
	AutoStart     string `json:"autoStart"`
	AutoStop      string `json:"autoStop"`
}

type VSwitch struct {
	Name   string `json:"name"`
	Node   string `json:"node"`
	Type   string `json:"type"`   // External / Internal / Private
	Uplink string `json:"uplink"` // physical adapter(s)
	SET    bool   `json:"set"`    // Switch Embedded Teaming
	SDN    bool   `json:"sdn"`    // VFP extension enabled (required for overlay networks)
}

type CSV struct {
	Name   string  `json:"name"`
	Path   string  `json:"path"`
	Owner  string  `json:"owner"`
	State  string  `json:"state"`
	SizeGB float64 `json:"sizeGB"`
	FreeGB float64 `json:"freeGB"`
}

type NCNode struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type NCStatus struct {
	Endpoint string   `json:"endpoint"`
	State    string   `json:"state"`
	Version  string   `json:"version"`
	Nodes    []NCNode `json:"nodes"`
}

// Resource is a Network Controller resource: a JSON object that must contain "id".
type Resource map[string]any

func (r Resource) ID() string {
	s, _ := r["id"].(string)
	return s
}

// SDN resource kinds.
const (
	KindVirtualNetworks = "virtualnetworks"
	KindLogicalNetworks = "logicalnetworks"
	KindNSGs            = "nsgs"
	KindLoadBalancers   = "loadbalancers"
	KindNetworkIfaces   = "networkinterfaces"
)

var SDNKinds = []string{KindVirtualNetworks, KindLogicalNetworks, KindNSGs, KindLoadBalancers, KindNetworkIfaces}

func ValidKind(k string) bool {
	for _, v := range SDNKinds {
		if v == k {
			return true
		}
	}
	return false
}

var (
	ErrNotFound   = errors.New("not found")
	ErrBadRequest = errors.New("bad request")
	ErrConflict   = errors.New("conflict")
)

func badRequest(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadRequest, fmt.Sprintf(format, a...))
}

// PowerActions are the supported VM power operations.
var PowerActions = []string{"start", "stop", "shutdown", "restart", "save", "pause", "resume"}

func ValidPowerAction(a string) bool {
	for _, v := range PowerActions {
		if v == a {
			return true
		}
	}
	return false
}

// Backend is implemented by the mock and the PowerShell remote layers.
type Backend interface {
	Nodes(ctx context.Context) ([]Node, error)
	VMs(ctx context.Context) ([]VM, error)
	CSVs(ctx context.Context) ([]CSV, error)
	VSwitches(ctx context.Context) ([]VSwitch, error)
	Topology(ctx context.Context) (Topology, error)
	VMPerf(ctx context.Context) ([]VMPerf, error)
	CreateVM(ctx context.Context, spec VMSpec) error
	CloneVM(ctx context.Context, vmID string, spec CloneSpec) error
	Images(ctx context.Context) (ImageLibrary, error)
	Tree(ctx context.Context, node string) ([]TreeEntry, error)
	AddImageFolders(ctx context.Context, paths []string) error
	RemoveImageFolder(ctx context.Context, path string) error
	CreateImage(ctx context.Context, vmID string, spec ImageSpec) error
	UpdateImage(ctx context.Context, path, name, os string) error
	DeleteImage(ctx context.Context, path string) error
	ISOs(ctx context.Context) (ISOLibrary, error)
	AddISOFolders(ctx context.Context, paths []string) error
	RemoveISOFolder(ctx context.Context, path string) error
	RenameISO(ctx context.Context, path, name string) error
	DeleteISO(ctx context.Context, path string) error
	UnclusteredVMs(ctx context.Context) ([]UnclusteredVM, error)
	RegisterVM(ctx context.Context, node, vmID string) error
	DeleteVM(ctx context.Context, vmID string, deleteFiles bool) error
	AddVMDisk(ctx context.Context, vmID string, d DiskSpec) error
	VMPower(ctx context.Context, vmID, action string) error
	LiveMigrate(ctx context.Context, vmID, destNode string) error
	// QuickMigrate moves a stopped (Off) or saved VM to destNode.
	QuickMigrate(ctx context.Context, vmID, destNode string) error

	CreateVolume(ctx context.Context, spec VolumeSpec) error
	ResizeVolume(ctx context.Context, name string, sizeGB int64) error
	DeleteVolume(ctx context.Context, name string, deleteData bool) error
	MaintainStorage(ctx context.Context, action, name string) error
	// LocateDisk turns the locate LED of a physical disk (addressed by PhysDisk.ID) on or off.
	LocateDisk(ctx context.Context, id string, on bool) error
	// NodeAction pauses (with drain) or resumes a cluster node: action is "pause" or "resume".
	NodeAction(ctx context.Context, node, action string) error
	// MoveCSV moves ownership of a cluster shared volume to another node.
	MoveCSV(ctx context.Context, name, node string) error
	HostSettings(ctx context.Context, node string) (HostSettings, error)
	SetHostSettings(ctx context.Context, h HostSettings) error
	VMSettings(ctx context.Context, vmID string) (VMSettings, error)
	SetVMSettings(ctx context.Context, vmID string, v VMSettings) error
	VMConfig(ctx context.Context, vmID string) (VMConfig, error)
	ChangeVM(ctx context.Context, vmID string, c VMChange) error
	NetAdapters(ctx context.Context, node string) ([]NetAdapter, error)
	BrowseFiles(ctx context.Context, node, dir string) (Listing, error)
	FindISOs(ctx context.Context, node string) ([]FileEntry, error)
	CreateVSwitch(ctx context.Context, spec VSwitchSpec) error
	DeleteVSwitch(ctx context.Context, node, name string) error

	NCStatus(ctx context.Context) (NCStatus, error)
	SDNList(ctx context.Context, kind string) ([]Resource, error)
	SDNCreate(ctx context.Context, kind string, r Resource) error
	SDNUpdate(ctx context.Context, kind string, r Resource) error
	SDNDelete(ctx context.Context, kind, id string) error
}

// ValidateResource performs shared validation of SDN resources.
func ValidateResource(kind string, r Resource) error {
	if !ValidKind(kind) {
		return badRequest("unknown kind %q", kind)
	}
	if r.ID() == "" {
		return badRequest("resource id is required")
	}
	return nil
}
