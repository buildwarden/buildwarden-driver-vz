package vz

import (
	"errors"
	"net/netip"
	"os"
	"slices"

	"github.com/buildwarden/buildwarden/driver"
	"github.com/buildwarden/buildwarden/driver/buildlink"
	"github.com/buildwarden/buildwarden/driver/resolvers"
)

// resolverRule is vz's reachability rule for the relay's upstream resolvers: a
// loopback or link-local one would be the relay VM's own, not the Mac's, and
// the relay routes the build link to the build VM.
func resolverRule(link buildlink.Link) resolvers.Rule {
	return resolvers.Rules(resolvers.Loopback, resolvers.LinkLocal,
		resolvers.BuildLink(link))
}

// relayResolvers is the relay's upstream resolvers and where they came from:
// [vm] dns when set, each entry checked by the rule and no host file read;
// otherwise the Mac's /etc/resolv.conf, minus those the rule excludes. An
// unusable [vm] dns entry, or no usable host resolver, is a fixable error.
func relayResolvers(read resolvers.ReadFile, link buildlink.Link,
	vmDNS []netip.Addr) (list []netip.Addr, source string, err error) {
	rule := resolverRule(link)
	if len(vmDNS) > 0 {
		list, err := resolvers.Check(vmDNS, rule)
		if err != nil {
			return nil, resolvers.VMDNS, vmDNSRefusal(err, link)
		}
		return list, resolvers.VMDNS, nil
	}
	const vmDNSFix = "or set [vm] dns in warden.toml to the DNS servers the relay " +
		"should use"
	host, source, err := resolvers.Mac(read)
	if err != nil {
		return nil, source, driver.Fixable("give the Mac a DNS server (a network "+
			"connection that lists one in "+resolvers.ResolvConf+"), "+vmDNSFix,
			"%v", err)
	}
	use, excluded := resolvers.Select(host, rule)
	if len(use) > 0 {
		return use, source, nil
	}
	if len(excluded) == 0 {
		return nil, source, driver.Fixable("give the Mac a DNS server (a network "+
			"connection that lists one in "+source+"), "+vmDNSFix,
			"the relay needs an upstream DNS server, and the Mac lists none in %s",
			source)
	}
	fix := "give the Mac an off-host DNS server"
	if slices.ContainsFunc(excluded, func(e resolvers.Excluded) bool {
		return resolvers.InLink(link, e.Addr)
	}) {
		fix += " outside the build link " + link.String() + ", or set [vm] build_link " +
			"in warden.toml (or --build-link) to a /30 that holds none of the Mac's " +
			"resolvers"
	}
	return nil, source, driver.Fixable(fix+", "+vmDNSFix,
		"the relay needs an upstream DNS server, and the Mac has only resolvers "+
			"its relay VM cannot use in %s: %s", source,
		resolvers.JoinExcluded(excluded))
}

// vmDNSRefusal is the fixable form of resolvers.Check's refusal.
func vmDNSRefusal(err error, link buildlink.Link) error {
	fix := "change or remove that entry in [vm] dns"
	var ue *resolvers.UnusableError
	if errors.As(err, &ue) && resolvers.InLink(link, ue.Addr) {
		fix += ", or set [vm] build_link in warden.toml (or --build-link) to a /30 " +
			"that holds none of [vm] dns"
	}
	return driver.Fixable(fix, "%v", err)
}

// setRelayDNS replaces req.DNS ([vm] dns) with the relay's resolvers, which
// the claim carries as upstream_dns.
func setRelayDNS(req *driver.BuildRequest, read resolvers.ReadFile) error {
	dns, _, err := relayResolvers(read, req.Link(), req.DNS)
	if err != nil {
		return err
	}
	req.DNS = dns
	return nil
}

// Resolvers is the relay's upstream resolvers on this Mac and their source
// ([vm] dns, or /etc/resolv.conf), or the refusal a build would get: what
// `warden doctor --driver vz` prints. vmDNS is [vm] dns.
func Resolvers(link buildlink.Link, vmDNS []netip.Addr) ([]netip.Addr, string, error) {
	return relayResolvers(os.ReadFile, link, vmDNS)
}
