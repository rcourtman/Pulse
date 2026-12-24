package hostagent

import "testing"

func TestTypedActionCatalogRejectsArgumentInjection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		catalog typedActionCatalog
		name    string
		args    []string
		valid   bool
	}{
		{typedActionCatalogPackage, "apt-get", []string{"-s", "-o", "Debug::NoLocking=1", "-o", "Dir::Bin::ischroot=/bin/false", "upgrade"}, true},
		{typedActionCatalogPackage, "apt-get", []string{"update"}, true},
		{typedActionCatalogPackage, "apt-get", []string{"clean"}, true},
		{typedActionCatalogPackage, "apt-get", []string{"-y", "--no-remove", "-o", "Dpkg::Options::=--force-confold", "-o", "Dir::Bin::ischroot=/bin/false", "upgrade"}, true},
		{typedActionCatalogPackage, "dpkg", []string{"--audit"}, true},
		{typedActionCatalogPackage, "apt-get", []string{"update", ";", "sh"}, false},
		{typedActionCatalogPackage, "apt-get", []string{"autoclean"}, false},
		{typedActionCatalogPackage, "apt-get", []string{"clean", "--simulate"}, false},
		{typedActionCatalogPackage, "/tmp/apt-get", []string{"update"}, false},
		{typedActionCatalogProxmox, "qm", []string{"status", "100"}, true},
		{typedActionCatalogProxmox, "pct", []string{"stop", "2147483647"}, true},
		{typedActionCatalogProxmox, "qm", []string{"shutdown", "100"}, true},
		{typedActionCatalogProxmox, "qm", []string{"reboot", "100"}, true},
		{typedActionCatalogProxmox, "pct", []string{"reboot", "2147483647"}, false},
		{typedActionCatalogProxmoxHandoff, "qm", []string{"start", "100"}, true},
		{typedActionCatalogProxmoxHandoff, "pct", []string{"reboot", "2147483647"}, true},
		{typedActionCatalogProxmoxHandoff, "qm", []string{"reboot", "100"}, false},
		{typedActionCatalogProxmoxHandoff, "qm", []string{"status", "100"}, false},
		{typedActionCatalogProxmox, "qm", []string{"start", "01"}, false},
		{typedActionCatalogProxmox, "qm", []string{"start", "100", "--skiplock"}, false},
		{typedActionCatalogProxmox, "sh", []string{"-c", "id"}, false},
		{typedActionCatalogContainerPackage, "pct", []string{"exec", "105", "--", "env", "LC_ALL=C", "apt-get", "update"}, true},
		{typedActionCatalogContainerPackage, "pct", []string{"exec", "105", "--", "dpkg", "--audit"}, true},
		{typedActionCatalogContainerPackage, "pct", []string{"exec", "105", "--", "env", "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive", "APT_LISTCHANGES_FRONTEND=none", "NEEDRESTART_MODE=a", "apt-get", "-y", "--no-remove", "-o", "Dpkg::Options::=--force-confold", "-o", "Dir::Bin::ischroot=/bin/false", "upgrade"}, true},
		{typedActionCatalogContainerPackage, "pct", []string{"exec", "105", "--", "sh", "-c", "id"}, false},
		{typedActionCatalogContainerPackage, "pct", []string{"exec", "105", "--", "env", "LD_PRELOAD=/tmp/x", "apt-get", "update"}, false},
		{typedActionCatalogContainerPackage, "pct", []string{"exec", "105", "--", "apt-get", "update", "&&", "id"}, false},
		{typedActionCatalogContainerPackage, "pct", []string{"exec", "105", "apt-get", "update"}, false},
		{typedActionCatalogContainerPackage, "pct", []string{"exec", "105;id", "--", "apt-get", "update"}, false},
		{typedActionCatalogContainerPackage, "pct", []string{"stop", "105"}, false},
		{typedActionCatalogContainerPackage, "qm", []string{"exec", "105", "--", "apt-get", "update"}, false},
		{typedActionCatalogContainerPackage, "apt-get", []string{"update"}, false},
		{typedActionCatalogPackage, "pct", []string{"exec", "105", "--", "apt-get", "update"}, false},
		{typedActionCatalogProxmox, "pct", []string{"exec", "105", "--", "apt-get", "update"}, false},
		{typedActionCatalogProbe, "true", nil, true},
		{typedActionCatalogProbe, "true", []string{"--help"}, false},
	}
	for _, test := range tests {
		err := validateTypedActionInvocation(test.catalog, test.name, test.args)
		if (err == nil) != test.valid {
			t.Fatalf("validate %s %s %v: err=%v valid=%v", test.catalog, test.name, test.args, err, test.valid)
		}
	}
}

func TestTypedActionCatalogForProxmoxInvocationSeparatesProviderHandoff(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		tool string
		verb string
		want typedActionCatalog
	}{
		{tool: "qm", verb: "status", want: typedActionCatalogProxmox},
		{tool: "pct", verb: "stop", want: typedActionCatalogProxmox},
		{tool: "qm", verb: "shutdown", want: typedActionCatalogProxmox},
		{tool: "qm", verb: "start", want: typedActionCatalogProxmoxHandoff},
		{tool: "pct", verb: "start", want: typedActionCatalogProxmoxHandoff},
		{tool: "qm", verb: "reboot", want: typedActionCatalogProxmox},
		{tool: "pct", verb: "reboot", want: typedActionCatalogProxmoxHandoff},
	} {
		if got := typedActionCatalogForProxmoxInvocation(test.tool, test.verb); got != test.want {
			t.Fatalf("%s %s catalog=%q want=%q", test.tool, test.verb, got, test.want)
		}
	}
}
