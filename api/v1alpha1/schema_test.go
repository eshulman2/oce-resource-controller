package v1alpha1_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	crdvalidation "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/listtype"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/util/json"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"
)

// Run the generated CRD rules with the validators used by the Kubernetes API server.
func TestAdmission(t *testing.T) {
	const rule = `{"id":"docs","binary":"/usr/bin/curl","host":"docs.example.test","ports":[{"from":443,"to":443}]}`
	const job = `{"name":"review","enabled":false,"prompt":"Review","schedule":{"kind":"every","everyMs":1000}}`
	const common = `"connectionRef":{"name":"server"}`
	const ceiling = common + `,"adoptID":"ins_123e4567-e89b-42d3-a456-426614174000"`
	const scoped = common + `,"namespaceRef":{"name":"team"}`
	const agent = scoped + `,"name":"review","configuration":{},"runtimeState":"Running"`
	const archiveSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const release = scoped + `,"digest":"` + archiveSHA + `","archiveSha256":"` + archiveSHA + `"`
	const connection = `"apiKeySecretRef":{"name":"oce-key","key":"token"}`
	const file = `{"name":"AGENTS.md","inline":""}`
	for _, tc := range []struct {
		name, plural, spec string
		valid              bool
	}{
		{"https", "oceconnections", connection + `,"url":"https://api.example.test"`, true},
		{"namespace-scoped probe", "oceconnections", connection + `,"url":"https://api.example.test","probeNamespaceID":"ns_01234567-0123-4123-8123-0123456789ab"`, true},
		{"empty probe namespace", "oceconnections", connection + `,"url":"https://api.example.test","probeNamespaceID":""`, false},
		{"invalid probe namespace", "oceconnections", connection + `,"url":"https://api.example.test","probeNamespaceID":"other"`, false},
		{"probe namespace traversal", "oceconnections", connection + `,"url":"https://api.example.test","probeNamespaceID":"../namespaces"`, false},
		{"port outside range", "oceconnections", connection + `,"url":"https://api.example.test:99999"`, false},
		{"IPv4-mapped IPv6", "oceconnections", connection + `,"url":"https://[::ffff:192.0.2.1]"`, true},
		{"http", "oceconnections", connection + `,"url":"http://api.example.test"`, false},
		{"no secret key", "oceconnections", `"url":"https://api.example.test","apiKeySecretRef":{"name":"key"}`, false},
		{"zero poll", "oceconnections", connection + `,"url":"https://api.example.test","pollInterval":"0s"`, false},
		{"namespace", "ocenamespaces", common + `,"name":"review"`, true},
		{"no connection", "ocenamespaces", `"name":"review"`, false},
		{"empty connection name", "ocenamespaces", `"name":"review","connectionRef":{"name":""}`, false},
		{"orphan template", "oceconnectiontemplates", common + `,"displayName":"review","destinations":[{"host":"example.test","port":443,"path":"/","method":"GET"}]`, false},
		{"no source material or adoption", "ocecredentialsources", scoped + `,"name":"identity"`, false},
		{"archive", "ocepluginreleases", release + `,"source":{"archiveConfigMapKeyRef":{"name":"package","key":"archive"}}`, true},
		{"unpinned archive", "ocepluginreleases", scoped + `,"source":{"archiveConfigMapKeyRef":{"name":"package","key":"archive"}}`, false},
		{"space in git hostname", "ocepluginreleases", release + `,"source":{"git":{"repositoryURL":"https://invalid host/example/repo","commit":"0123456789abcdef0123456789abcdef01234567"}}`, false},
		{"moving branch", "ocepluginreleases", release + `,"source":{"git":{"repositoryURL":"https://github.com/example/repo","commit":"main"}}`, false},
		{"ceiling", "ocenetworkpolicyceilings", ceiling + `,"rules":[` + rule + `]`, true},
		{"ceiling needs adoption", "ocenetworkpolicyceilings", common + `,"rules":[]`, false},
		{"ceiling wrong adoption", "ocenetworkpolicyceilings", common + `,"adoptID":"agent","rules":[]`, false},
		{"ceiling needs rules", "ocenetworkpolicyceilings", ceiling, false},
		{"ceiling explicit empty", "ocenetworkpolicyceilings", ceiling + `,"rules":[]`, true},
		{"duplicate rule IDs", "ocenetworkpolicyceilings", ceiling + `,"rules":[` + rule + "," + rule + `]`, false},
		{"inverted ports", "ocenetworkpolicyceilings", ceiling + `,"rules":[` + strings.Replace(rule, "443", "444", 1) + `]`, false},
		{"explicit network and job clears", "oceagents", agent + `,"networkPolicy":{"additions":[]},"automations":[]`, true},
		{"network requires additions", "oceagents", agent + `,"networkPolicy":{}`, false},
		{"grant and job", "oceagents", agent + `,"networkPolicy":{"additions":[` + rule + `]},"automations":[` + job + `]`, true},
		{"explicit binary", "oceagents", agent + `,"networkPolicy":{"additions":[` + strings.Replace(rule, `"binary":"/usr/bin/curl",`, "", 1) + `]}`, false},
		{"relative binary", "oceagents", agent + `,"networkPolicy":{"additions":[` + strings.Replace(rule, "/usr", "usr", 1) + `]}`, false},
		{"invalid host", "oceagents", agent + `,"networkPolicy":{"additions":[` + strings.Replace(rule, "docs.", "https://", 1) + `]}`, false},
		{"bad port", "oceagents", agent + `,"networkPolicy":{"additions":[` + strings.Replace(rule, "443", "0", 1) + `]}`, false},
		{"opaque job ID", "oceagents", agent + `,"automations":[` + strings.Replace(job, `"name"`, `"adoptID":"job:1 native","name"`, 1) + `]`, true},
		{"traversal job ID", "oceagents", agent + `,"automations":[` + strings.Replace(job, `"name"`, `"adoptID":"..","name"`, 1) + `]`, false},
		{"duplicate jobs", "oceagents", agent + `,"automations":[` + job + "," + job + `]`, false},
		{"explicit enabled", "oceagents", agent + `,"automations":[` + strings.Replace(job, `"enabled":false,`, "", 1) + `]`, false},
		{"invalid interval", "oceagents", agent + `,"automations":[` + strings.Replace(job, "1000", "9007199254740992", 1) + `]`, false},
		{"zero interval", "oceagents", agent + `,"automations":[` + strings.Replace(job, "1000", "0", 1) + `]`, false},
		{"at", "oceagents", agent + `,"automations":[` + strings.Replace(job, `"every","everyMs":1000`, `"at","at":"2030-02-01T11:00:00Z"`, 1) + `]`, true},
		{"invalid date", "oceagents", agent + `,"automations":[` + strings.Replace(job, `"every","everyMs":1000`, `"at","at":"Monday"`, 1) + `]`, false},
		{"cron", "oceagents", agent + `,"automations":[` + strings.Replace(job, `"every","everyMs":1000`, `"cron","expr":"0 8 * * *","tz":"UTC"`, 1) + `]`, true},
		{"ambiguous schedule", "oceagents", agent + `,"automations":[` + strings.Replace(job, `"every"`, `"every","tz":"UTC"`, 1) + `]`, false},
		{"missing expression", "oceagents", agent + `,"automations":[` + strings.Replace(job, `"every","everyMs":1000`, `"cron"`, 1) + `]`, false},
		{"no workspace", "oceagents", agent, true},
		{"inline empty content", "oceagents", agent + `,"workspaceFiles":[` + file + `]`, true},
		{"workspace from config map", "oceagents", agent + `,"workspaceFiles":[{"name":"USER.md","configMapKeyRef":{"name":"workspace","key":"user"}}]`, true},
		{"ambiguous workspace", "oceagents", agent + `,"workspaceFiles":[{"name":"USER.md","inline":"content","configMapKeyRef":{"name":"workspace","key":"user"}}]`, false},
		{"missing workspace source", "oceagents", agent + `,"workspaceFiles":[{"name":"USER.md"}]`, false},
		{"workspace duplicate", "oceagents", agent + `,"workspaceFiles":[` + file + "," + file + `]`, false},
		{"workspace contains NUL", "oceagents", agent + `,"workspaceFiles":[{"name":"USER.md","inline":"a\u0000b"}]`, false},
		{"workspace exceeds byte limit", "oceagents", agent + `,"workspaceFiles":[{"name":"USER.md","inline":"` + strings.Repeat("é", 8193) + `"}]`, false},
		{"unrecognized workspace", "oceagents", agent + `,"workspaceFiles":[{"name":"other.md","inline":"text"}]`, false},
		{"invalid execution mode", "oceagents", agent + `,"executionMode":"arbitrary"`, false},
		{"empty harness reference", "oceagents", agent + `,"harnessCredentialSourceRef":{}`, false},
		{"ambiguous plugin", "oceagents", agent + `,"plugins":[{"catalogID":"builtin","pluginReleaseRef":{"name":"p"},"enabled":true}]`, false},
		{"managed plugin pin", "oceagents", agent + `,"plugins":[{"catalogID":"occ-plugin:review@1.0.0","enabled":true,"releaseSha256":"` + archiveSHA + `"}]`, true},
		{"malformed plugin pin", "oceagents", agent + `,"plugins":[{"catalogID":"occ-plugin:review@1.0.0","enabled":true,"releaseSha256":"latest"}]`, false},
		{"invalid runtime", "oceagents", strings.Replace(agent, "Running", "Unknown", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "config", "crd", "bases", "oce.openclaw.dev_"+tc.plural+".yaml"))
			if err != nil {
				t.Fatal(err)
			}
			var crd apiextv1.CustomResourceDefinition
			if err := yaml.UnmarshalStrict(data, &crd); err != nil {
				t.Fatal(err)
			}
			var internal apiext.JSONSchemaProps
			if err := apiextv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(crd.Spec.Versions[0].Schema.OpenAPIV3Schema, &internal, nil); err != nil {
				t.Fatal(err)
			}
			structural, err := schema.NewStructural(&internal)
			if err != nil {
				t.Fatal(err)
			}
			validator, _, err := validation.NewSchemaValidator(&internal)
			if err != nil {
				t.Fatal(err)
			}
			var obj map[string]any
			if err := json.Unmarshal([]byte(`{"spec":{`+tc.spec+`}}`), &obj); err != nil {
				t.Fatal(err)
			}
			path := field.NewPath("resource")
			errs := validation.ValidateCustomResource(path, obj, validator)
			errs = append(errs, listtype.ValidateListSetsAndMaps(path, structural, obj)...)
			rules := cel.NewValidator(structural, true, celconfig.PerCallLimit)
			celErrs, _ := rules.Validate(t.Context(), path, structural, obj, nil, celconfig.RuntimeCELCostBudget)
			errs = append(errs, celErrs...)
			if (len(errs) == 0) != tc.valid {
				t.Errorf("valid=%t, want %t; errors=%v", len(errs) == 0, tc.valid, errs)
			}
		})
	}
}

func TestInstallableCRDs(t *testing.T) {
	paths, err := filepath.Glob("../../config/crd/bases/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 7 {
		t.Fatalf("found %d CRDs", len(paths))
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var crd apiextv1.CustomResourceDefinition
			if err := yaml.UnmarshalStrict(data, &crd); err != nil {
				t.Fatal(err)
			}
			apiextv1.SetObjectDefaults_CustomResourceDefinition(&crd)
			var internal apiext.CustomResourceDefinition
			if err := apiextv1.Convert_v1_CustomResourceDefinition_To_apiextensions_CustomResourceDefinition(&crd, &internal, nil); err != nil {
				t.Fatal(err)
			}
			if errs := crdvalidation.ValidateCustomResourceDefinition(t.Context(), &internal); len(errs) != 0 {
				t.Fatal(errs)
			}
		})
	}
}
