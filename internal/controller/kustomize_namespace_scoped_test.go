package controller_test

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

const (
	testManagerRole        = "memcached-operator-manager-role"
	testManagerRoleBinding = "memcached-operator-manager-rolebinding"
	testWatchedNamespaceA  = "team-a"
	testWatchedNamespaceB  = "team-b"
)

// objectKey identifies a rendered object. The namespace is empty for a cluster-scoped one.
func objectKey(kind, namespace, name string) string {
	return kind + " " + namespace + "/" + name
}

// documentsByKey splits the output of a kustomize build into its documents.
func documentsByKey(t *testing.T, output string) map[string]string {
	t.Helper()
	docs := map[string]string{}
	for _, doc := range strings.Split(output, "\n---\n") {
		var object metav1.PartialObjectMetadata
		if err := yaml.Unmarshal([]byte(doc), &object); err != nil {
			t.Fatalf("cannot unmarshal a document of the build: %v", err)
		}
		docs[objectKey(object.Kind, object.Namespace, object.Name)] = doc
	}
	return docs
}

// unmarshalDocument reads the document with the given key into object and fails the
// test when the build does not contain it.
func unmarshalDocument(t *testing.T, docs map[string]string, key string, object any) {
	t.Helper()
	doc, ok := docs[key]
	if !ok {
		t.Fatalf("kustomize build output does not contain %s", key)
	}
	if err := yaml.Unmarshal([]byte(doc), object); err != nil {
		t.Fatalf("cannot unmarshal %s: %v", key, err)
	}
}

// watchedNamespaces returns the sorted, non-empty items of --watch-namespaces in the
// args of the manager container.
func watchedNamespaces(t *testing.T, deployment *appsv1.Deployment) []string {
	t.Helper()
	var values []string
	for _, container := range deployment.Spec.Template.Spec.Containers {
		if container.Name != "manager" {
			continue
		}
		for _, arg := range container.Args {
			if value, ok := strings.CutPrefix(arg, "--watch-namespaces="); ok {
				values = append(values, value)
			}
		}
	}
	if len(values) != 1 {
		t.Fatalf("manager container has %d --watch-namespaces args, want 1", len(values))
	}
	namespaces := slices.DeleteFunc(strings.Split(values[0], ","), func(namespace string) bool {
		return namespace == ""
	})
	slices.Sort(namespaces)
	return namespaces
}

// checkAccessWhereItWatches requires that the operator watches exactly the namespaces in
// want, and that its ServiceAccount has the rules of config/rbac/role.yaml in each of them.
func checkAccessWhereItWatches(t *testing.T, output, deploymentKey string, want []string) {
	t.Helper()
	docs := documentsByKey(t, output)

	var deployment appsv1.Deployment
	unmarshalDocument(t, docs, deploymentKey, &deployment)
	watched := watchedNamespaces(t, &deployment)
	if !slices.Equal(watched, want) {
		t.Fatalf("operator watches %v, want %v", watched, want)
	}

	source, err := loadRBACRole()
	if err != nil {
		t.Fatalf("cannot load config/rbac/role.yaml: %v", err)
	}
	wantSubjects := []rbacv1.Subject{{
		Kind:      rbacv1.ServiceAccountKind,
		Name:      deployment.Spec.Template.Spec.ServiceAccountName,
		Namespace: deployment.Namespace,
	}}
	for _, namespace := range watched {
		var role rbacv1.Role
		unmarshalDocument(t, docs, objectKey("Role", namespace, testManagerRole), &role)
		if !reflect.DeepEqual(role.Rules, source.Rules) {
			t.Errorf("Role in %s has rules %v, want those of config/rbac/role.yaml: %v", namespace, role.Rules, source.Rules)
		}

		var binding rbacv1.RoleBinding
		unmarshalDocument(t, docs, objectKey("RoleBinding", namespace, testManagerRoleBinding), &binding)
		wantRef := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}
		if binding.RoleRef != wantRef {
			t.Errorf("RoleBinding in %s references %v, want %v", namespace, binding.RoleRef, wantRef)
		}
		if !reflect.DeepEqual(binding.Subjects, wantSubjects) {
			t.Errorf("RoleBinding in %s has subjects %v, want %v", namespace, binding.Subjects, wantSubjects)
		}
	}
}

// buildTemporaryOverlay writes the kustomization.yaml of each directory in overlays below
// a temporary directory and renders the one in ".". {config} in a file stands for the path
// to config/, which must be relative because kustomize rejects absolute paths to local
// directories.
func buildTemporaryOverlay(t *testing.T, overlays map[string]string) (string, error) {
	t.Helper()
	configDir, err := rbacConfigPath("..")
	if err != nil {
		t.Fatalf("cannot locate config/: %v", err)
	}
	// On macOS the temporary directory is behind a symlink, and a relative path that
	// starts there would point elsewhere.
	overlay, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("cannot resolve the temporary directory: %v", err)
	}
	for name, content := range overlays {
		dir := filepath.Join(overlay, name)
		relativeConfig, err := filepath.Rel(dir, configDir)
		if err != nil {
			t.Fatalf("cannot reach config/ from %s: %v", dir, err)
		}
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		content = strings.ReplaceAll(content, "{config}", relativeConfig)
		if err := os.WriteFile(filepath.Join(dir, "kustomization.yaml"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	relativeOverlay, err := filepath.Rel(configDir, overlay)
	if err != nil {
		t.Fatalf("cannot reach %s from config/: %v", overlay, err)
	}
	return kustomizeBuild(relativeOverlay)()
}

func TestKustomizeBuildNamespaceScoped_ReplacesTheClusterRole(t *testing.T) {
	want := documentsByKey(t, kustomizeOutput(t, buildDefaultOverlay))
	for _, key := range []string{
		objectKey(testKindClusterRole, "", testManagerRole),
		objectKey("ClusterRoleBinding", "", testManagerRoleBinding),
	} {
		if _, ok := want[key]; !ok {
			t.Fatalf("config/default does not contain %s", key)
		}
		delete(want, key)
	}
	for _, namespace := range []string{testWatchedNamespaceA, testWatchedNamespaceB} {
		want[objectKey("Role", namespace, testManagerRole)] = ""
		want[objectKey("RoleBinding", namespace, testManagerRoleBinding)] = ""
	}

	got := documentsByKey(t, kustomizeOutput(t, buildNamespaceScopedOverlay))
	for _, key := range slices.Sorted(maps.Keys(want)) {
		if _, ok := got[key]; !ok {
			t.Errorf("config/namespace-scoped does not contain %s", key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(got)) {
		if _, ok := want[key]; !ok {
			t.Errorf("config/namespace-scoped contains the unexpected object %s", key)
		}
	}
}

func TestKustomizeBuildNamespaceScoped_GrantsAccessWhereItWatches(t *testing.T) {
	checkAccessWhereItWatches(t, kustomizeOutput(t, buildNamespaceScopedOverlay),
		objectKey("Deployment", "memcached-operator-system", "memcached-operator-controller-manager"),
		[]string{testWatchedNamespaceA, testWatchedNamespaceB})
}

func TestKustomizeBuildNamespaceScoped_FollowsTheOperatorNamespace(t *testing.T) {
	output, err := buildTemporaryOverlay(t, map[string]string{
		"operator": `
namespace: cache-operator
namePrefix: tenant-
resources:
  - {config}/default
`,
		".": `
resources:
  - operator
components:
  - {config}/namespace-scoped/scope
  - {config}/namespace-scoped/team-a
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkAccessWhereItWatches(t, output,
		objectKey("Deployment", "cache-operator", "tenant-memcached-operator-controller-manager"),
		[]string{testWatchedNamespaceA})
}

func TestKustomizeBuildNamespaceScoped_RejectsABrokenNamespaceList(t *testing.T) {
	tests := []struct {
		name     string
		overlays map[string]string
		wantErr  string
	}{
		{
			name: "same namespace twice",
			overlays: map[string]string{".": `
resources:
  - {config}/default
components:
  - {config}/namespace-scoped/scope
  - {config}/namespace-scoped/team-a
  - {config}/namespace-scoped/team-a
`},
			wantErr: "already registered id",
		},
		{
			name: "component without a namespace",
			overlays: map[string]string{
				"unnamed": `
apiVersion: kustomize.config.k8s.io/v1alpha1
kind: Component
components:
  - {config}/namespace-scoped/watch
`,
				".": `
resources:
  - {config}/default
components:
  - {config}/namespace-scoped/scope
  - unnamed
`,
			},
			wantErr: "is missing for replacement source",
		},
		{
			name: "scope not listed",
			overlays: map[string]string{".": `
resources:
  - {config}/default
components:
  - {config}/namespace-scoped/team-a
`},
			wantErr: "cannot merge or replace",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := buildTemporaryOverlay(t, tt.overlays)
			if err == nil {
				t.Fatal("kustomize build succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("kustomize build failed with %v, want an error that contains %q", err, tt.wantErr)
			}
		})
	}
}
