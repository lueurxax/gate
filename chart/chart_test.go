// Package chart checks what the Helm chart would install.
package chart

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/lueurxax/gate/internal/web"
)

// manifest holds the fields that the tests need, mostly of a Deployment and an
// Ingress.
type manifest struct {
	Kind     string
	Metadata struct {
		Annotations map[string]string
	}
	Spec struct {
		Replicas int
		Strategy struct{ Type string }
		Template struct {
			Metadata struct{ Labels map[string]string }
			Spec     pod
		}

		IngressClassName string `yaml:"ingressClassName"`
		Rules            []struct{ Host string }
		TLS              []struct{ Hosts []string }
	}
}

type pod struct {
	AutomountServiceAccountToken *bool `yaml:"automountServiceAccountToken"`
	SecurityContext              struct {
		RunAsNonRoot   bool                  `yaml:"runAsNonRoot"`
		SeccompProfile struct{ Type string } `yaml:"seccompProfile"`
	} `yaml:"securityContext"`
	Containers []struct {
		Image           string
		Args            []string
		Env             []variable
		SecurityContext struct {
			AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
			ReadOnlyRootFilesystem   bool  `yaml:"readOnlyRootFilesystem"`
			Capabilities             struct{ Drop []string }
		} `yaml:"securityContext"`
	}
}

type variable struct {
	Name, Value string
	ValueFrom   struct {
		SecretKeyRef struct{ Name, Key string } `yaml:"secretKeyRef"`
	} `yaml:"valueFrom"`
}

func (m manifest) env(name string) variable {
	for _, v := range m.Spec.Template.Spec.Containers[0].Env {
		if v.Name == name {
			return v
		}
	}
	return variable{}
}

// helm renders the chart with the given flags.
func helm(flags ...string) ([]byte, error) {
	// Helm is another process, and "go test" doesn't know which files it reads.
	// Looking at them here keeps an old result from being repeated after a
	// template has changed.
	for _, dir := range []string{".", "../deploy"} {
		_ = filepath.WalkDir(dir, func(string, fs.DirEntry, error) error { return nil })
	}
	out, err := exec.Command("helm", append([]string{"template", "gate", "."}, flags...)...).Output()
	var failed *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return nil, errors.New("these tests need helm: https://helm.sh/docs/intro/install")
	case errors.As(err, &failed):
		return nil, fmt.Errorf("helm: %s", failed.Stderr)
	}
	return out, err
}

// render returns the objects of the chart by their kind.
func render(t *testing.T, flags ...string) map[string]manifest {
	t.Helper()
	out, err := helm(flags...)
	if err != nil {
		t.Fatal(err)
	}
	return parse(t, out)
}

func parse(t *testing.T, out []byte) map[string]manifest {
	t.Helper()
	objects := map[string]manifest{}
	for d := yaml.NewDecoder(bytes.NewReader(out)); ; {
		var m manifest
		if err := d.Decode(&m); errors.Is(err, io.EOF) {
			return objects
		} else if err != nil {
			t.Fatal(err)
		}
		objects[m.Kind] = m
	}
}

func TestHostIsRequired(t *testing.T) {
	t.Parallel()
	if _, err := helm(); err == nil || !strings.Contains(err.Error(), "ingress.host") {
		t.Fatalf("the error must name the missing value: %v", err)
	}
}

// Agents and phones get PUBLIC_URL and come back through the Ingress.
func TestPublicURLMatchesIngress(t *testing.T) {
	t.Parallel()
	objects := render(t, "--set", "ingress.host=gate.example.com")
	if url := objects["Deployment"].env("PUBLIC_URL").Value; url != "https://gate.example.com" {
		t.Errorf("PUBLIC_URL is %q", url)
	}
	ingress := objects["Ingress"].Spec
	if len(ingress.Rules) != 1 || ingress.Rules[0].Host != "gate.example.com" {
		t.Errorf("rules: %+v", ingress.Rules)
	}
	if len(ingress.TLS) != 1 || !slices.Equal(ingress.TLS[0].Hosts, []string{"gate.example.com"}) {
		t.Errorf("tls: %+v", ingress.TLS)
	}
}

func TestDatabaseURLComesFromSecret(t *testing.T) {
	t.Parallel()
	url := render(t, "--set", "ingress.host=gate.example.com,database.secretName=mine,database.secretKey=dsn")["Deployment"].env("DATABASE_URL")
	if url.Value != "" || url.ValueFrom.SecretKeyRef.Name != "mine" || url.ValueFrom.SecretKeyRef.Key != "dsn" {
		t.Fatalf("DATABASE_URL: %+v", url)
	}
}

// Notifications work with all five settings or with none, and nobody may read
// the key in the manifest.
func TestPushKeyComesFromSecret(t *testing.T) {
	t.Parallel()
	const host = "ingress.host=gate.example.com,"
	for _, v := range render(t, "--set", host)["Deployment"].Spec.Template.Spec.Containers[0].Env {
		if strings.HasPrefix(v.Name, "APNS_") {
			t.Errorf("%s is set without apns.secretName", v.Name)
		}
	}
	d := render(t, "--set", host+"apns.secretName=mine,apns.teamID=TEAM7731,apns.topic=com.example.gate")["Deployment"]
	for name, key := range map[string]string{"APNS_KEY": "key", "APNS_KEY_ID": "key-id"} {
		if v := d.env(name); v.Value != "" || v.ValueFrom.SecretKeyRef.Name != "mine" || v.ValueFrom.SecretKeyRef.Key != key {
			t.Errorf("%s: %+v", name, v)
		}
	}
	for name, want := range map[string]string{"APNS_TEAM_ID": "TEAM7731", "APNS_TOPIC": "com.example.gate", "APNS_ENVIRONMENT": "production"} {
		if got := d.env(name).Value; got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	for missing, rest := range map[string]string{"apns.teamID": "apns.topic=com.example.gate", "apns.topic": "apns.teamID=TEAM7731"} {
		if _, err := helm("--set", host+"apns.secretName=mine,"+rest); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("the error must name %s: %v", missing, err)
		}
	}
}

// People write these rules by hand, so quotes, a colon and several lines have to
// arrive as they are.
func TestRulesReachTheServer(t *testing.T) {
	t.Parallel()
	if v := render(t, "--set", "ingress.host=gate.example.com")["Deployment"].env("RULES"); v.Name != "" {
		t.Errorf("RULES is set without a value: %+v", v)
	}
	file := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(file, []byte("rules: |\n  Only \"plans\": no code.\n  # Ask Anya.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := render(t, "--set", "ingress.host=gate.example.com", "-f", file)["Deployment"].env("RULES").Value; got != "Only \"plans\": no code.\n# Ask Anya.\n" {
		t.Errorf("RULES is %q", got)
	}
}

// The server doesn't start with such rules, and by then the old one is gone.
func TestWrongRulesStopTheInstallation(t *testing.T) {
	t.Parallel()
	longest := strings.Repeat("ø", web.MaxRules-1)
	for values, refused := range map[string]bool{
		"rules: " + longest + "ø":               false,
		"rules: |\n  ø\n\n  " + longest[2:]:     false, // the server joins the lines with one space
		"rules: " + longest + "øø":              true,
		"rules: [Only plans, Nothing on money]": true,
		"rules: {customers: nothing}":           true,
	} {
		file := filepath.Join(t.TempDir(), "values.yaml")
		if err := os.WriteFile(file, []byte(values), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := helm("--set", "ingress.host=gate.example.com", "-f", file); (err != nil) != refused || refused && !strings.Contains(err.Error(), "rules must be one text of up to 300 characters") {
			t.Errorf("%.40s: %v", values, err)
		}
	}
}

// Helm reads a number in a file as 8.388608e+07, and Kubernetes refuses a
// variable that is not a string.
func TestPlainMemoryLimitWorks(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(file, []byte("goMemLimit: 83886080"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		want  string
		flags []string
	}{
		{"80MiB", nil},
		{"83886080", []string{"--set", "goMemLimit=83886080"}},
		{"83886080", []string{"-f", file}},
	} {
		out, err := helm(append(c.flags, "--set", "ingress.host=gate.example.com")...)
		if err != nil {
			t.Fatal(err)
		}
		if got := regexp.MustCompile(`name: GOMEMLIMIT\n(?: *#.*\n)? *value: (.*)`).FindSubmatch(out); got == nil || string(got[1]) != `"`+c.want+`"` {
			t.Errorf("%v: %s, want %q in quotes", c.flags, got, c.want)
		}
	}
}

// Migrations run at start and the limits of requests live in memory, so two
// servers must never work side by side, not even during an update.
func TestOneServerAtATime(t *testing.T) {
	t.Parallel()
	d := render(t, "--set", "ingress.host=gate.example.com")["Deployment"].Spec
	if d.Replicas != 1 || d.Strategy.Type != "Recreate" {
		t.Fatalf("replicas %d, strategy %q", d.Replicas, d.Strategy.Type)
	}
}

// The namespace enforces the restricted Pod Security rules: a pod that breaks
// them never starts.
func TestPodFollowsRestrictedRules(t *testing.T) {
	t.Parallel()
	p := render(t, "--set", "ingress.host=gate.example.com")["Deployment"].Spec.Template.Spec
	if !p.SecurityContext.RunAsNonRoot || p.SecurityContext.SeccompProfile.Type != "RuntimeDefault" {
		t.Errorf("pod: %+v", p.SecurityContext)
	}
	c := p.Containers[0].SecurityContext
	if c.AllowPrivilegeEscalation == nil || *c.AllowPrivilegeEscalation || !slices.Equal(c.Capabilities.Drop, []string{"ALL"}) {
		t.Errorf("container: %+v", c)
	}
	// These two are ours: the server writes no files and never asks Kubernetes.
	if !c.ReadOnlyRootFilesystem {
		t.Error("the root filesystem is writable")
	}
	if p.AutomountServiceAccountToken == nil || *p.AutomountServiceAccountToken {
		t.Error("the pod gets a token for the Kubernetes API")
	}
}

func appVersion(t *testing.T) string {
	t.Helper()
	about, err := os.ReadFile("Chart.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var chart struct {
		AppVersion string `yaml:"appVersion"`
	}
	if err := yaml.Unmarshal(about, &chart); err != nil || chart.AppVersion == "" {
		t.Fatalf("no appVersion: %v", err)
	}
	return chart.AppVersion
}

func TestDigestWinsOverTag(t *testing.T) {
	t.Parallel()
	for flags, want := range map[string]string{
		"image.repository=example.com/gate,image.tag=v7,image.digest=sha256:abc": "example.com/gate@sha256:abc",
		"image.repository=example.com/gate,image.tag=v7":                         "example.com/gate:v7",
		"image.repository=example.com/gate":                                      "example.com/gate:" + appVersion(t),
	} {
		if got := render(t, "--set", "ingress.host=gate.example.com,"+flags)["Deployment"].Spec.Template.Spec.Containers[0].Image; got != want {
			t.Errorf("%s: %q, want %q", flags, got, want)
		}
	}
}

// The paths /w/... and /u/... are secrets, and the proxy must not write them
// down. The names are compared in full: Traefik silently ignores an annotation
// with a mistake in the prefix, and a mistake after it takes the whole Ingress
// away.
func TestExampleKeepsSecretsOutOfLogs(t *testing.T) {
	t.Parallel()
	ingress := render(t, "-f", "../deploy/example/values.yaml")["Ingress"]
	want := map[string]string{
		"cert-manager.io/issuer":                                        "letsencrypt",
		"traefik.ingress.kubernetes.io/router.entrypoints":              "websecure",
		"traefik.ingress.kubernetes.io/router.observability.accesslogs": "false",
		"traefik.ingress.kubernetes.io/router.observability.tracing":    "false",
	}
	if !maps.Equal(ingress.Metadata.Annotations, want) {
		t.Errorf("annotations: %v", ingress.Metadata.Annotations)
	}
	if ingress.Spec.IngressClassName != "traefik" {
		t.Errorf("class %q", ingress.Spec.IngressClassName)
	}
}

// A digest in the example would go on installing an old version after the chart
// has moved to a new one. The name may be that of your own image.
func TestExampleInstallsVersionOfChart(t *testing.T) {
	t.Parallel()
	image := render(t, "-f", "../deploy/example/values.yaml")["Deployment"].Spec.Template.Spec.Containers[0].Image
	if tag := ":" + appVersion(t); strings.Contains(image, "@") || !strings.HasSuffix(image, tag) {
		t.Errorf("image %q, want one with the tag %s and without a digest", image, tag)
	}
}

// All commands of the example go through this script. The current context may be
// another cluster, so the script never falls back to it.
func TestClusterScriptNamesItsCluster(t *testing.T) {
	t.Parallel()
	bin := t.TempDir()
	for _, name := range []string{"kubectl", "helm"} { // these only show how they were called
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho "+name+" \"$@\"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	run := func(context string, args ...string) (string, error) {
		c := exec.Command("../deploy/example/cluster.sh", args...)
		c.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "GATE_CONTEXT=" + context}
		out, err := c.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	for want, args := range map[string][]string{
		"kubectl --context mine --namespace gate get pods": {"kubectl", "get", "pods"},
		"helm --kube-context mine --namespace gate list":   {"helm", "list"},
	} {
		if got, err := run("mine", args...); err != nil || got != want {
			t.Errorf("%v: %q, %v, want %q", args, got, err, want)
		}
	}
	if out, err := run("", "kubectl", "get", "pods"); err == nil || !strings.Contains(out, "GATE_CONTEXT") {
		t.Errorf("without a context the script must stop and name GATE_CONTEXT: %q, %v", out, err)
	}
}

// Whoever takes over the server must not get from it into the rest of the
// cluster or send the messages away.
func TestServerReachesOnlyItsOwn(t *testing.T) {
	t.Parallel()
	file, err := os.ReadFile("../deploy/example/network.yaml")
	if err != nil {
		t.Fatal(err)
	}
	type labels struct {
		MatchLabels map[string]string `yaml:"matchLabels"`
	}
	var policy struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string
		Metadata   any
		Spec       struct {
			PodSelector labels   `yaml:"podSelector"`
			PolicyTypes []string `yaml:"policyTypes"`
			Egress      []struct {
				To []struct {
					NamespaceSelector labels                `yaml:"namespaceSelector"`
					PodSelector       labels                `yaml:"podSelector"`
					IPBlock           struct{ CIDR string } `yaml:"ipBlock"`
				}
				Ports []struct {
					Protocol string
					Port     int
				}
			}
		}
	}
	d := yaml.NewDecoder(bytes.NewReader(file))
	d.KnownFields(true) // a field like endPort could open more than this test sees
	if err := d.Decode(&policy); err != nil {
		t.Fatal(err)
	}
	if policy.Kind != "NetworkPolicy" || !slices.Equal(policy.Spec.PolicyTypes, []string{"Egress"}) {
		t.Errorf("%s for %v", policy.Kind, policy.Spec.PolicyTypes)
	}
	pod := render(t, "-f", "../deploy/example/values.yaml")["Deployment"].Spec.Template.Metadata.Labels
	if name := pod["app.kubernetes.io/name"]; name == "" || !maps.Equal(policy.Spec.PodSelector.MatchLabels, map[string]string{"app.kubernetes.io/name": name}) {
		t.Errorf("the policy is for %v, the server has %v", policy.Spec.PodSelector.MatchLabels, pod)
	}
	var got []string
	for _, rule := range policy.Spec.Egress {
		var to, ports []string
		for _, t := range rule.To {
			to = append(to, fmt.Sprintf("pods %v in %v, network %q", t.PodSelector.MatchLabels, t.NamespaceSelector.MatchLabels, t.IPBlock.CIDR))
		}
		for _, p := range rule.Ports {
			ports = append(ports, fmt.Sprintf("%s %d", p.Protocol, p.Port))
		}
		got = append(got, strings.Join(to, " or ")+": "+strings.Join(ports, ", "))
	}
	if want := []string{
		`pods map[k8s-app:kube-dns] in map[kubernetes.io/metadata.name:kube-system], network "": UDP 53, TCP 53`,
		`pods map[app.kubernetes.io/name:gate-postgres] in map[], network "": TCP 5432`,
		`pods map[] in map[], network "17.0.0.0/8": TCP 2197`,
	}; !slices.Equal(got, want) {
		t.Errorf("the server may connect to\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// When a row breaks a constraint, PostgreSQL quotes the row in the details of
// the error, and rows hold the texts of messages.
func TestDatabaseKeepsTextsOutOfItsLog(t *testing.T) {
	t.Parallel()
	file, err := os.ReadFile("../deploy/example/postgres.yaml")
	if err != nil {
		t.Fatal(err)
	}
	args := parse(t, file)["StatefulSet"].Spec.Template.Spec.Containers[0].Args
	if !slices.Contains(args, "-clog_error_verbosity=terse") {
		t.Errorf("args: %q", args)
	}
}
