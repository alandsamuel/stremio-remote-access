package pairing

import (
	"encoding/binary"
	"net"
	"net/netip"
	"syscall"
	"unsafe"
)

var getIPNetTable = syscall.NewLazyDLL("iphlpapi.dll").NewProc("GetIpNetTable")

// Layout of MIB_IPNETTABLE: a row count, then rows of
// index (4), address length (4), hardware address (8), IPv4 address (4), type (4).
const (
	arpHeader   = 4
	arpRow      = 24
	arpInvalid  = 2
	macLen      = 6
	arpAttempts = 3
)

// neighborMAC returns the hardware address Windows knows for an IPv4 address, or "".
// It only reads the list of recent contacts and sends nothing. Addresses behind a
// router or VPN such as Tailscale are not in it.
func neighborMAC(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Unmap().Is4() {
		return ""
	}
	size := uint32(4 << 10)
	for range arpAttempts { // the list can grow between two calls
		table := make([]byte, size)
		result, _, _ := getIPNetTable.Call(uintptr(unsafe.Pointer(&table[0])), uintptr(unsafe.Pointer(&size)), 0)
		switch syscall.Errno(result) {
		case 0:
			return findMAC(table, addr.Unmap().As4())
		case syscall.ERROR_INSUFFICIENT_BUFFER:
		default:
			return ""
		}
	}
	return ""
}

func findMAC(table []byte, ip [4]byte) string {
	count := int(binary.LittleEndian.Uint32(table))
	for i := 0; i < count && arpHeader+(i+1)*arpRow <= len(table); i++ {
		row := table[arpHeader+i*arpRow:]
		length, kind := binary.LittleEndian.Uint32(row[4:]), binary.LittleEndian.Uint32(row[20:])
		mac := net.HardwareAddr(row[8 : 8+macLen])
		if [4]byte(row[16:20]) == ip && length == macLen && kind != arpInvalid && mac.String() != "00:00:00:00:00:00" {
			return mac.String()
		}
	}
	return ""
}
