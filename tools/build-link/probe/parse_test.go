package main

import (
	"reflect"
	"slices"
	"testing"

	"github.com/buildwarden/buildwarden-driver-vz/tools/build-link/report"
)

// The tools' output below is macOS's, as a build VM shows it.

func TestParseRoute(t *testing.T) {
	out := `   route to: default
destination: default
       mask: default
    gateway: 100.127.255.253
  interface: en0
      flags: <UP,GATEWAY,DONE,STATIC,PRCLONING,GLOBAL>
`
	if gw, iface := parseRoute(out); gw != "100.127.255.253" || iface != "en0" {
		t.Errorf("parseRoute = %q, %q", gw, iface)
	}
}

func TestParseIfconfig(t *testing.T) {
	out := `lo0: flags=8049<UP,LOOPBACK,RUNNING,MULTICAST> mtu 16384
	inet 127.0.0.1 netmask 0xff000000
	inet6 ::1 prefixlen 128
	inet6 fe80::1%lo0 prefixlen 64 scopeid 0x1
en0: flags=8863<UP,BROADCAST,SMART,RUNNING,SIMPLEX,MULTICAST> mtu 1500
	ether 2:0:c:aa:0:2
	inet6 fe80::c:aaff:fe00:2%en0 prefixlen 64 secured scopeid 0x4
	inet 100.127.255.254 netmask 0xfffffffc broadcast 100.127.255.255
	media: autoselect
	status: active
utun0: flags=8051<UP,POINTOPOINT,RUNNING,MULTICAST> mtu 1380
	inet6 fe80::1234%utun0 prefixlen 64 scopeid 0x6
`
	want := []report.Iface{
		{Name: "lo0", Inet: []string{"127.0.0.1"}, Inet6: []string{"::1", "fe80::1"}},
		{Name: "en0", Status: "active", Ether: "02:00:0c:aa:00:02",
			Inet: []string{"100.127.255.254"}, Inet6: []string{"fe80::c:aaff:fe00:2"}},
		{Name: "utun0", Inet6: []string{"fe80::1234"}},
	}
	if got := parseIfconfig(out); !reflect.DeepEqual(got, want) {
		t.Errorf("parseIfconfig =\n%+v\nwant\n%+v", got, want)
	}
}

func TestParseNetstat(t *testing.T) {
	out := `Name       Mtu   Network       Address            Ipkts Ierrs     Ibytes    Opkts ` +
		`Oerrs     Obytes  Coll
en0        1500  <Link#4>      02:00:0c:aa:00:02     1234     0    901234      987     0` +
		`     65432     0
en0        1500  100.127.255.252 100.127.255.254       20     -      1200       30     -` +
		`      2000     -
`
	in, out2, err := parseNetstat(out)
	if err != nil || in != 1234 || out2 != 987 {
		t.Errorf("parseNetstat = %d, %d, %v", in, out2, err)
	}
	if _, _, err := parseNetstat("Name Mtu\n"); err == nil {
		t.Error("parseNetstat of no link row")
	}
}

func TestParseIoreg(t *testing.T) {
	out := `+-o pci1af4,1041@5  <class IOPCIDevice, id 0x100000312, registered, matched>
  | {
  |   "vendor-id" = <f41a0000>
  |   "device-id" = <41100000>
  |   "class-code" = <00000200>
  |   "name" = <"pci1af4,1041">
  | }
  | 
  +-o AppleVirtIONetwork  <class AppleVirtIONetwork, id 0x100000400, registered>
      {
        "vendor-id" = <ffff0000>
      }
      
+-o pci106b,1a0d@9  <class IOPCIDevice, id 0x100000320, registered, matched, active>
  | {
  |   "vendor-id" = <6b100000>
  |   "device-id" = <0d1a0000>
  |   "class-code" = <00800700>
  | }
  | 
  +-o AppleVirtIOPCITransport  <class AppleVirtIOPCITransport, id 0x100000410, registered>
    | {
    |   "IOProviderClass" = "IOPCIDevice"
    |   "vendor-id" = <ffff0000>
    | }
    | 
    +-o AppleVirtIOSocket  <class AppleVirtIOSocket, id 0x100000420, registered>
        {
          "IOProviderClass" = "AppleVirtIOTransport"
        }
        
+-o pci106b,1a05@0  <class IOPCIDevice, id 0x100000300, registered>
    {
      "vendor-id" = <6b100000>
      "device-id" = <051a0000>
      "class-code" = <00000600>
    }
`
	want := []report.Device{
		{Name: "pci1af4,1041@5", Vendor: 0x1af4, Device: 0x1041, Class: 0x020000,
			Drivers: []string{"AppleVirtIONetwork"}},
		{Name: "pci106b,1a0d@9", Vendor: 0x106b, Device: 0x1a0d, Class: 0x078000,
			Drivers: []string{"AppleVirtIOPCITransport", "AppleVirtIOSocket"}},
		{Name: "pci106b,1a05@0", Vendor: 0x106b, Device: 0x1a05, Class: 0x060000},
	}
	if got := parseIoreg(out); !reflect.DeepEqual(got, want) {
		t.Errorf("parseIoreg =\n%+v\nwant\n%+v", got, want)
	}
}

// TestIoregDepth: the probe reads deep enough to see the function driver
// above each device's transport: at -d2 every Apple virtio device shows
// only AppleVirtIOPCITransport, which cannot tell a platform device from a
// channel.
func TestIoregDepth(t *testing.T) {
	if !slices.Contains(ioregArgs, "-d3") {
		t.Errorf("ioreg %v does not read three levels (-d3)", ioregArgs)
	}
}

func TestParseARP(t *testing.T) {
	out := `? (100.127.255.253) at 2:bd:0:0:0:1 on en0 ifscope [ethernet]
? (169.254.169.254) at (incomplete) on en0 [ethernet]
? (10.0.0.1) at 0:11:22:33:44:55 on en1 ifscope [ethernet]
`
	want := map[string]string{"100.127.255.253": "02:bd:00:00:00:01", "169.254.169.254": ""}
	if got := parseARP(out, "en0"); !reflect.DeepEqual(got, want) {
		t.Errorf("parseARP = %v", got)
	}
}

func TestParsePing6(t *testing.T) {
	out := `PING6(56=40+8+8 bytes) fe80::c:aaff:fe00:2%en0 --> ff02::1%en0
16 bytes from fe80::c:aaff:fe00:2%en0, icmp_seq=0 hlim=64 time=0.1 ms
16 bytes from fe80::c:aaff:fe00:2%en0, icmp_seq=1 hlim=64 time=0.1 ms
16 bytes from fe80::99%en0, icmp_seq=1 hlim=64 time=0.4 ms
`
	want := []string{"fe80::c:aaff:fe00:2", "fe80::99"}
	if got := parsePing6(out); !reflect.DeepEqual(got, want) {
		t.Errorf("parsePing6 = %v", got)
	}
}

func TestLinkLocal(t *testing.T) {
	if got := linkLocal("02:bd:00:00:00:01"); got != "fe80::bd:ff:fe00:1" {
		t.Errorf("linkLocal = %s", got)
	}
	if got := linkLocal("nonsense"); got != "" {
		t.Errorf("linkLocal of nonsense = %q", got)
	}
}
