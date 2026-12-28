// Package manifests checks the actual Kustomize output used for installation.
package manifests_test

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"slices"
	"testing"

	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/listtype"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apimachinery/pkg/util/yaml"
	celconfig "k8s.io/apiserver/pkg/apis/cel"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
)

func render(t *testing.T, path string) []unstructured.Unstructured {
	t.Helper()
	kubectl, err := exec.LookPath("kubectl")
	if err != nil {
		t.Skip("install kubectl to run offline Kustomize checks")
	}
	cmd := exec.CommandContext(t.Context(), kubectl, "kustomize", "../../config/"+path)
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("render %s: %v", path, err)
	}
	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(output), 4096)
	var objects []unstructured.Unstructured
	for {
		var obj unstructured.Unstructured
		err := decoder.Decode(&obj)
		if errors.Is(err, io.EOF) {
			return objects
		}
		if err != nil {
			t.Fatal(err)
		}
		objects = append(objects, obj)
	}
}

func TestSamplesMatchInstalledSchema(t *testing.T) {
	definitions := map[string]*apiextv1.JSONSchemaProps{}
	for _, obj := range render(t, "crd") {
		var crd apiextv1.CustomResourceDefinition
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &crd); err != nil {
			t.Fatal(err)
		}
		for _, v := range crd.Spec.Versions {
			if v.Served {
				definitions[crd.Spec.Group+"/"+v.Name+"/"+crd.Spec.Names.Kind] = v.Schema.OpenAPIV3Schema
			}
		}
	}
	for _, obj := range render(t, "samples") {
		t.Run(obj.GetKind()+"/"+obj.GetName(), func(t *testing.T) {
			if obj.GetNamespace() != "oce-system" {
				t.Fatal("sample is outside the manager namespace")
			}
			if obj.GetAPIVersion() == "v1" && obj.GetKind() == "ConfigMap" {
				return
			}
			def := definitions[obj.GetAPIVersion()+"/"+obj.GetKind()]
			if def == nil {
				t.Fatal("sample has no served CRD")
			}
			suspended, _, _ := unstructured.NestedBool(obj.Object, "spec", "suspend")
			if !suspended {
				t.Fatal("example could initiate OCE requests when applied")
			}
			var props apiext.JSONSchemaProps
			if err := apiextv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(def, &props, nil); err != nil {
				t.Fatal(err)
			}
			s, err := schema.NewStructural(&props)
			if err != nil {
				t.Fatal(err)
			}
			validator, _, err := validation.NewSchemaValidator(&props)
			if err != nil {
				t.Fatal(err)
			}
			path := field.NewPath("sample")
			errs := validation.ValidateCustomResource(path, obj.Object, validator)
			errs = append(errs, listtype.ValidateListSetsAndMaps(path, s, obj.Object)...)
			rules := cel.NewValidator(s, true, celconfig.PerCallLimit)
			celErrs, _ := rules.Validate(t.Context(), path, s, obj.Object, nil, celconfig.RuntimeCELCostBudget)
			if errs = append(errs, celErrs...); len(errs) != 0 {
				t.Fatal(errs)
			}
		})
	}
}

func TestSampleCredentialProjections(t *testing.T) {
	var agent api.OceAgent
	sources := map[string]api.OceCredentialSource{}
	for _, obj := range render(t, "samples") {
		switch obj.GetKind() {
		case "OceAgent":
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &agent); err != nil {
				t.Fatal(err)
			}
		case "OceCredentialSource":
			var source api.OceCredentialSource
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &source); err != nil {
				t.Fatal(err)
			}
			sources[source.Name] = source
		}
	}
	if agent.Spec.HarnessCredentialSourceRef == nil {
		t.Fatal("sample agent has no model login")
	}
	model := agent.Spec.HarnessCredentialSourceRef.Name
	if _, ok := sources[model]; !ok {
		t.Fatal("sample has no declaration for the model login")
	}
	direct := false
	for _, binding := range agent.Spec.CredentialSources {
		source, ok := sources[binding.SourceRef.Name]
		if !ok {
			t.Fatalf("missing sample source %s", binding.SourceRef.Name)
		}
		if source.Name == model {
			if binding.Environment != "" {
				t.Error("model login must not specify an environment variable")
			}
			continue
		}
		if source.Spec.ConnectionTemplateRef != nil {
			direct = true
			if binding.Environment != "EXAMPLE_SERVICE_KEY" {
				t.Error("template-backed sample needs an allowed environment variable")
			}
		}
	}
	if !direct {
		t.Fatal("sample has no direct template-backed binding")
	}
}

func TestSamplePolicyAndAutomations(t *testing.T) {
	var agent api.OceAgent
	var ceiling api.OceNetworkPolicyCeiling
	connections := map[string]api.OCEConnectionSpec{}
	for _, obj := range render(t, "samples") {
		switch obj.GetKind() {
		case "OceAgent":
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &agent); err != nil {
				t.Fatal(err)
			}
		case "OceNetworkPolicyCeiling":
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &ceiling); err != nil {
				t.Fatal(err)
			}
		case "OCEConnection":
			var conn api.OCEConnection
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &conn); err != nil {
				t.Fatal(err)
			}
			connections[conn.Name] = conn.Spec
		}
	}
	if ceiling.Spec.AdoptID == "" || agent.Spec.NetworkPolicy == nil || len(agent.Spec.NetworkPolicy.Additions) == 0 {
		t.Fatal("examples need an adopted ceiling and a declared agent network addition")
	}
	admin, okAdmin := connections[ceiling.Spec.ConnectionRef.Name]
	agentConn, okAgent := connections[agent.Spec.ConnectionRef.Name]
	if !okAdmin || !okAgent || admin.URL != agentConn.URL || admin.APIKeySecretRef == agentConn.APIKeySecretRef {
		t.Fatal("ceiling and agent must use distinct credentials for the same OCE installation")
	}
	for _, grant := range agent.Spec.NetworkPolicy.Additions {
		if !slices.ContainsFunc(ceiling.Spec.Rules, func(rule api.NetworkGrant) bool {
			return grant.Host == rule.Host && grant.Binary == rule.Binary && slices.Equal(grant.Ports, rule.Ports)
		}) {
			t.Errorf("sample ceiling does not cover agent grant %q", grant.ID)
		}
	}
	if len(agent.Spec.Automations) == 0 {
		t.Fatal("missing sample automation")
	}
	for _, job := range agent.Spec.Automations {
		if job.Enabled || (job.Schedule.Kind == "cron" && job.Schedule.TZ == "") {
			t.Errorf("sample job %q must be disabled and cron examples need an explicit time zone", job.Name)
		}
	}
}
