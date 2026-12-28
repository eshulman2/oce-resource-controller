package manifests_test

import (
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestManagerIdentityAndAccess(t *testing.T) {
	const namespace = "oce-system"
	var sa corev1.ServiceAccount
	var role rbacv1.Role
	var rb rbacv1.RoleBinding
	var deployment appsv1.Deployment

	for _, obj := range render(t, "default") {
		if obj.GetNamespace() != namespace {
			t.Fatalf("%s/%s is outside the watch namespace", obj.GetKind(), obj.GetName())
		}
		var target any
		switch obj.GroupVersionKind().GroupKind().String() {
		case "ServiceAccount":
			target = &sa
		case "Role.rbac.authorization.k8s.io":
			target = &role
		case "RoleBinding.rbac.authorization.k8s.io":
			target = &rb
		case "Deployment.apps":
			target = &deployment
		default:
			t.Fatalf("unexpected kind in manager installation: %s", obj.GroupVersionKind())
		}
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, target); err != nil {
			t.Fatal(err)
		}
	}
	if sa.Name == "" || deployment.Spec.Template.Spec.ServiceAccountName != sa.Name {
		t.Fatal("manager does not run under the rendered ServiceAccount")
	}
	if role.Name == "" || rb.RoleRef.Kind != "Role" || rb.RoleRef.Name != role.Name {
		t.Fatal("binding does not reference the rendered Role")
	}
	want := rbacv1.Subject{Kind: "ServiceAccount", Name: sa.Name, Namespace: namespace}
	if !slices.Equal(rb.Subjects, []rbacv1.Subject{want}) {
		t.Fatalf("binding grants access to unexpected subjects %v", rb.Subjects)
	}
	for _, rule := range role.Rules {
		if slices.Contains(rule.APIGroups, "*") || slices.Contains(rule.Resources, "*") || slices.Contains(rule.Verbs, "*") {
			t.Fatal("manager has a wildcard grant")
		}
		if slices.Contains(rule.APIGroups, "") && (slices.Contains(rule.Resources, "secrets") || slices.Contains(rule.Resources, "configmaps")) {
			for _, verb := range rule.Verbs {
				if !slices.Contains([]string{"get", "list", "watch"}, verb) {
					t.Fatalf("manager may %s local credential or configuration data", verb)
				}
			}
		}
	}
}
