package signin

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	terminalKey = `SYSTEM\CurrentControlSet\Control\Terminal Server`
	listenerKey = terminalKey + `\WinStations\RDP-Tcp`
	policyKey   = `SOFTWARE\Policies\Microsoft\Windows NT\Terminal Services`
)

// Probe checks the service and its IPv4 listener as well as local and policy
// configuration. It cannot promise firewall reachability or account rights.
func Probe() Status {
	if homeEdition() {
		return Status{State: "home"}
	}
	denied, err := dword(terminalKey, "fDenyTSConnections")
	if err != nil {
		return Status{State: "unknown"}
	}
	if denied != 0 {
		return Status{State: "disabled"}
	}
	if v, err := dword(policyKey, "fDenyTSConnections"); err == nil {
		if v != 0 {
			return Status{State: "policy"}
		}
	} else if !missing(err) {
		return Status{State: "unknown"}
	}
	nla, err := dword(policyKey, "UserAuthentication")
	if missing(err) {
		nla, err = dword(listenerKey, "UserAuthentication")
	}
	if err != nil {
		return Status{State: "unknown"}
	}
	if nla != 1 {
		return Status{State: "nla"}
	}
	port, err := dword(listenerKey, "PortNumber")
	if err != nil || port < 1 || port > 65535 {
		return Status{State: "unknown"}
	}
	pid, err := servicePID()
	if err != nil {
		return Status{State: "unknown"}
	}
	if pid == 0 {
		return Status{State: "service"}
	}
	table := listenerTable()
	if len(table) < 4 {
		return Status{State: "unknown"}
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return Status{State: "unknown"}
	}
	var adapters []adapter
	for _, nic := range interfaces {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagLoopback != 0 {
			continue
		}
		row := windows.MibIfRow2{InterfaceIndex: uint32(nic.Index)}
		if windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &row) != nil || row.OperStatus != windows.IfOperStatusUp ||
			row.InterfaceGuid == (windows.GUID{}) || row.NetworkGuid == (windows.GUID{}) {
			continue
		}
		a := adapter{name: nic.Name, device: row.InterfaceGuid.String(), network: row.NetworkGuid.String()}
		addrs, err := nic.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if prefix, err := netip.ParsePrefix(addr.String()); err == nil && prefix.Addr().Is4() {
				a.addresses = append(a.addresses, prefix.Addr())
			}
		}
		adapters = append(adapters, a)
	}
	return listeners(uint16(port), pid, table, adapters)
}

func missing(err error) bool {
	return errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND)
}

func dword(path, key string) (uint64, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return 0, err
	}
	defer k.Close()
	value, kind, err := k.GetIntegerValue(key)
	if err == nil && kind != registry.DWORD {
		err = registry.ErrUnexpectedType
	}
	return value, err
}

func homeEdition() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return false
	}
	defer k.Close()
	edition, _, err := k.GetStringValue("EditionID")
	return err == nil && (strings.HasPrefix(edition, "Core") || strings.HasPrefix(edition, "Starter"))
}

func servicePID() (uint32, error) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(scm)
	name, err := windows.UTF16PtrFromString("TermService")
	if err != nil {
		return 0, err
	}
	service, err := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(service)
	var result windows.SERVICE_STATUS_PROCESS
	var needed uint32
	err = windows.QueryServiceStatusEx(service, windows.SC_STATUS_PROCESS_INFO, (*byte)(unsafe.Pointer(&result)), uint32(unsafe.Sizeof(result)), &needed)
	if err != nil || result.CurrentState != windows.SERVICE_RUNNING {
		return 0, err
	}
	return result.ProcessId, nil
}

var getExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

func listenerTable() []byte {
	const ownerPIDListener = 3
	size := uint32(4096)
	for range 4 {
		if size < 4 || size > 4<<20 {
			return nil
		}
		buf := make([]byte, size)
		status, _, _ := getExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, ownerPIDListener, 0)
		if status == 0 && size <= uint32(len(buf)) {
			return buf[:size]
		}
		if status != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil
		}
	}
	return nil
}
