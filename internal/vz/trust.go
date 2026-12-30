package vz

import (
	"bytes"
	"crypto/sha1" // the key macOS names a certificate by, not a signature
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/buildwarden/buildwarden/driver"
)

// This file makes the relay's certificate a trusted root of the macOS guest, in
// the build's own clone of the disk and before the guest boots, which is where
// executor-initialize (INIT-21) puts it: macOS 27.2.1 lets no program in a guest
// without a user do it, root or not. What it writes is Apple's own file, and not
// documented. A supported way would replace it: the idea
// macos-supported-root-trust.

// trustFile is where macOS keeps the trust settings of an administrator, on the
// disk's Data volume.
const trustFile = "private/var/protected/trustd/private/Admin.plist"

// mountDir is where the clone's volumes are mounted, in the build's work
// directory. It is there only while the clone may be attached, so reap looks for
// an attached disk where it finds one.
const mountDir = "mnt"

// macTool runs one of macOS's own tools to its end and returns what it wrote on
// standard output. Its error has what the tool said. Tests replace it.
var macTool = func(name string, args ...string) (string, error) {
	var out, all strings.Builder
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = &out, &all
	err := cmd.Run()
	if err != nil {
		said := strings.Join(strings.Fields(all.String()+" "+out.String()), " ")
		err = fmt.Errorf("%s %s: %w: %s", name, args[0], err, said)
	}
	return out.String(), err
}

// trustError is what a user sees of a certificate that was not made trusted.
func trustError(fix string, err error) error {
	return driver.Fixable(fix, "making the relay's certificate trusted in the macOS "+
		"guest: %s", strings.ReplaceAll(err.Error(), "\n", "; "))
}

// relayCertificate is the relay's certificate in the build's output directory, where
// warden writes it before it says that the relay is claimed (DRV-92).
type relayCertificate struct {
	file string
	// earlier is what the file held before the relay was reported: an earlier
	// build's certificate, in an output directory that is used again.
	earlier []byte
}

// certificateIn is the certificate to come in the output directory dir. It is called
// before the relay is reported to warden.
func certificateIn(dir string) relayCertificate {
	c := relayCertificate{file: filepath.Join(dir, "ca.cert.pem")}
	// Whatever is wrong with the file is read's to say, if warden leaves it so.
	c.earlier, _ = os.ReadFile(c.file)
	return c
}

// read is the certificate of this build's relay, once warden has claimed it. Every
// relay makes its own, so a file that is still what it was is an earlier build's:
// the guest would trust a certificate that no server shows it.
func (c relayCertificate) read() ([]byte, error) {
	got, err := os.ReadFile(c.file)
	if err == nil && len(c.earlier) > 0 && bytes.Equal(got, c.earlier) {
		err = fmt.Errorf("%s is still an earlier build's", c.file)
	}
	if err != nil {
		return nil, trustError("build into another output directory (--output). If "+
			"that fails the same way, the fault is in what started this driver: "+
			"the driver contract (DRV-92) has it write the relay's certificate "+
			"there before it says that the relay is claimed, as warden does", err)
	}
	return got, nil
}

// trustRelay makes the relay's certificate, in PEM form, a trusted root of the
// guest that boots from disk, the build's clone in workDir. On any failure it
// leaves the clone detached, or says how to detach it; the caller boots nothing.
func trustRelay(disk, workDir string, certificate []byte) error {
	err := func() error {
		settings, err := trustSettings(certificate, time.Now())
		if err != nil {
			return err
		}
		mnt := filepath.Join(workDir, mountDir)
		if err := os.Mkdir(mnt, 0o700); err != nil {
			return err
		}
		if err := writeTrust(disk, mnt, settings); err != nil {
			if left := detachLeft(workDir); left != nil {
				return errors.Join(err, left) // mnt stays, for reap
			}
			return errors.Join(err, os.Remove(mnt))
		}
		return os.Remove(mnt)
	}()
	if err != nil {
		return trustError("run the build again. If it fails the same way with an "+
			"image of a newer macOS, that macOS may keep its trust settings "+
			"elsewhere: build from the image before it (warden image list), and "+
			"report it", err)
	}
	return nil
}

// trustSettings is the trust file that has the certificate as a trusted root
// for every use, which is what an entry without a trustSettings member means.
func trustSettings(certificate []byte, now time.Time) ([]byte, error) {
	block, _ := pem.Decode(certificate)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("the relay's certificate is not in PEM form")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("the relay's certificate: %w", err)
	}
	return trustPlist(sha1.Sum(cert.Raw), cert.RawIssuer, cert.SerialNumber, now)
}

// trustPlist is the file's text for a certificate with this SHA-1 fingerprint, DER
// issuer and serial number. macOS finds the certificate by all three.
func trustPlist(hash [sha1.Size]byte, issuer []byte, serial *big.Int,
	now time.Time) ([]byte, error) {
	// The serial number is the content of its DER INTEGER: with a zero byte
	// before a first bit that is set, and one zero byte for the number 0.
	der, err := asn1.Marshal(serial)
	if err != nil {
		return nil, fmt.Errorf("the relay's certificate's serial number: %w", err)
	}
	var number asn1.RawValue
	if _, err := asn1.Unmarshal(der, &number); err != nil {
		return nil, fmt.Errorf("the relay's certificate's serial number: %w", err)
	}
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" `+
		`"http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>trustList</key><dict><key>%X</key><dict>`+
		`<key>issuerName</key><data>%s</data><key>modDate</key><date>%s</date>`+
		`<key>serialNumber</key><data>%s</data></dict></dict>`+
		`<key>trustVersion</key><integer>1</integer></dict></plist>
`, hash, b64(issuer), now.UTC().Format("2006-01-02T15:04:05Z"), b64(number.Bytes)), nil
}

// wholeDisk finds the device of the whole disk in what hdiutil prints of an
// attached image, one line for each device.
var wholeDisk = regexp.MustCompile(`(?m)^(/dev/disk\d+)\s+GUID_partition_scheme\b`)

// writeTrust attaches the disk with its volumes under mnt, writes the trust file
// into the Data volume and detaches the disk. A disk that would not detach is an
// error too: the guest must not boot from one that the Mac has mounted.
func writeTrust(disk, mnt string, settings []byte) error {
	out, err := macTool("hdiutil", "attach", "-nobrowse", "-mountroot", mnt, disk)
	if err != nil {
		return err
	}
	dev := wholeDisk.FindStringSubmatch(out)
	if dev == nil {
		return fmt.Errorf("hdiutil attach named no disk: %s",
			strings.Join(strings.Fields(out), " "))
	}
	err = writeTrustFile(filepath.Join(mnt, "Data"), settings)
	return errors.Join(err, detach(dev[1]))
}

// writeTrustFile writes the trust file into the Data volume mounted at data. It
// makes no directory: one that is missing means that this macOS keeps the file
// elsewhere. No link in the image can lead it to a file of the Mac's.
func writeTrustFile(data string, settings []byte) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("writing /%s on the build's disk: %w", trustFile, err)
		}
	}()
	vol, err := os.OpenRoot(data)
	if err != nil {
		return err
	}
	defer func() { _ = vol.Close() }()
	if _, err := vol.Lstat(trustFile); err == nil {
		// The relay ends every HTTPS connection of a build with its own
		// certificate, so another root would serve none of them.
		status("the image has trust settings of its own: in this build the relay's " +
			"certificate takes their place")
		if err := vol.Remove(trustFile); err != nil {
			return err
		}
	}
	f, err := vol.OpenFile(trustFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	// Whatever the user's umask, the guest's trustd can read it: it need not be root.
	err = f.Chmod(0o644)
	if err == nil {
		_, err = f.Write(settings)
	}
	return errors.Join(err, f.Close())
}

// How often and how long a disk is asked to detach, and for how long none is
// seen before none is taken to be there; tests shorten them.
var (
	detachTries  = 10
	detachPause  = 500 * time.Millisecond
	detachSettle = 2 * time.Second
)

// detach detaches the disk dev, again while something on the Mac, as Spotlight,
// still reads it.
func detach(dev string) error {
	for try := 1; ; try++ {
		_, err := macTool("hdiutil", "detach", dev)
		if err == nil || try == detachTries {
			return err
		}
		time.Sleep(detachPause)
	}
}

// detachLeft detaches, by force, each disk image attached from the work directory
// dir. A hdiutil that was attaching one outlives a driver that is killed over it,
// so it waits for that first, and for detachSettle in case only the tool was
// killed and the system still finishes the work.
func detachLeft(dir string) error {
	start := time.Now()
	last := errors.New("hdiutil is still attaching it")
	for {
		busy, err := attaching(dir)
		if err != nil {
			return err
		}
		disks, err := attachedDisks(dir)
		if err != nil {
			return err
		}
		if !busy && len(disks) == 0 {
			if time.Since(start) >= detachSettle {
				return nil
			}
		} else if time.Since(start) >= detachSettle+reapWait {
			return fmt.Errorf("a disk image in %s is still attached (%s; hdiutil "+
				"detach -force <disk> detaches one): %w", dir,
				strings.Join(disks, " "), last)
		}
		for _, d := range disks {
			// The next look decides: a disk that is gone meanwhile is no failure.
			if _, err := macTool("hdiutil", "detach", d, "-force"); err != nil {
				last = err
			}
		}
		time.Sleep(detachPause)
	}
}

// inDir reports whether text names a path in the work directory dir. Its name is
// this one build's, and alone is compared: macOS writes a temporary directory
// with and without /private before it.
func inDir(text, dir string) bool {
	return strings.Contains(text, "/"+filepath.Base(dir)+"/")
}

// attaching reports whether a hdiutil still attaches an image in dir.
func attaching(dir string) (bool, error) {
	out, err := macTool("ps", "-A", "-ww", "-o", "args=")
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(out) {
		if strings.Contains(line, "hdiutil attach ") && inDir(line, dir) {
			return true, nil
		}
	}
	return false, nil
}

// attachedDisks are the devices of the attached disk images in dir, from hdiutil
// info: for each image a list of fields, the image's path among them, and then its
// devices.
func attachedDisks(dir string) ([]string, error) {
	out, err := macTool("hdiutil", "info")
	if err != nil {
		return nil, err
	}
	var disks []string
	for _, image := range strings.Split(out, "\nimage-path")[1:] {
		path, _, _ := strings.Cut(image, "\n")
		if !inDir(path, dir) {
			continue
		}
		dev := wholeDisk.FindStringSubmatch(image)
		if dev == nil {
			return nil, fmt.Errorf("hdiutil info names no disk for the image%s", path)
		}
		disks = append(disks, dev[1])
	}
	return disks, nil
}
