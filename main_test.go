package main

import (
	"context"
	"os"
	"testing"

	"github.com/go-logr/logr"
	rainbondv1alpha1 "github.com/goodrain/rainbond-operator/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"
)

func TestStartupTriggerUpgradesCleanupSchema(t *testing.T) {
	raw, err := os.ReadFile("config/crd/bases/rainbond.io_rbdcomponents.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var definition unstructured.Unstructured
	if err := yaml.Unmarshal(raw, &definition); err != nil {
		t.Fatal(err)
	}
	versions, _, _ := unstructured.NestedSlice(definition.Object, "spec", "versions")
	for _, raw := range versions {
		unstructured.RemoveNestedField(raw.(map[string]interface{}), "schema", "openAPIV3Schema", "properties", "spec", "properties", "registryCoordination")
	}
	unstructured.SetNestedSlice(definition.Object, versions, "spec", "versions")
	dynamicClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), &definition)
	scheme := runtime.NewScheme()
	rainbondv1alpha1.AddToScheme(scheme)
	trigger := &rainbondClusterReconcileTrigger{Client: fake.NewFakeClientWithScheme(scheme), SchemaClient: dynamicClient, Log: logr.Discard()}
	if err := trigger.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !trigger.NeedLeaderElection() {
		t.Fatal("schema update must run in the elected operator")
	}
	updated, err := dynamicClient.Resource(schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}).Get(context.Background(), definition.GetName(), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	versions, _, _ = unstructured.NestedSlice(updated.Object, "spec", "versions")
	for _, raw := range versions {
		version := raw.(map[string]interface{})
		if version["name"] == "v1alpha1" {
			_, found, _ := unstructured.NestedMap(version, "schema", "openAPIV3Schema", "properties", "spec", "properties", "registryCoordination")
			if !found {
				t.Fatal("operator startup left the cleanup field unavailable")
			}
		}
	}
}

func TestStartupTriggerReconcilesClustersAndComponents(t *testing.T) {
	t.Setenv("OPERATOR_VERSION", "test-version")

	scheme := runtime.NewScheme()
	if err := rainbondv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add Rainbond scheme: %v", err)
	}
	cluster := &rainbondv1alpha1.RainbondCluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "rainbondcluster",
			Namespace:   "rbd-system",
			Annotations: map[string]string{"keep": "cluster"},
		},
	}
	api := &rainbondv1alpha1.RbdComponent{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "rbd-api",
			Namespace:   "rbd-system",
			Annotations: map[string]string{"keep": "api"},
		},
	}
	appUI := &rainbondv1alpha1.RbdComponent{
		ObjectMeta: metav1.ObjectMeta{Name: "rbd-app-ui", Namespace: "rbd-system"},
	}
	k8sClient := fake.NewFakeClientWithScheme(scheme, cluster, api, appUI)
	trigger := &rainbondClusterReconcileTrigger{Client: k8sClient, Log: logr.Discard()}

	if err := trigger.Start(context.Background()); err != nil {
		t.Fatalf("run startup trigger: %v", err)
	}

	assertOperatorVersionAnnotation(t, k8sClient, client.ObjectKeyFromObject(cluster), &rainbondv1alpha1.RainbondCluster{}, "cluster")
	assertOperatorVersionAnnotation(t, k8sClient, client.ObjectKeyFromObject(api), &rainbondv1alpha1.RbdComponent{}, "api")
	assertOperatorVersionAnnotation(t, k8sClient, client.ObjectKeyFromObject(appUI), &rainbondv1alpha1.RbdComponent{}, "")
}

func TestStartupTriggerSkipsObjectsAlreadyReconciledByVersion(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := rainbondv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add Rainbond scheme: %v", err)
	}
	component := &rainbondv1alpha1.RbdComponent{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "rbd-api",
			Namespace: "rbd-system",
			Annotations: map[string]string{
				operatorVersionAnnotation:    "test-version",
				operatorUpdateTimeAnnotation: "preserved-time",
			},
		},
	}
	k8sClient := fake.NewFakeClientWithScheme(scheme, component)
	trigger := &rainbondClusterReconcileTrigger{Client: k8sClient, Log: logr.Discard()}

	trigger.triggerObjectReconcile(context.Background(), component, "test-version", "RbdComponent")

	updated := &rainbondv1alpha1.RbdComponent{}
	if err := k8sClient.Get(context.Background(), client.ObjectKeyFromObject(component), updated); err != nil {
		t.Fatalf("get component: %v", err)
	}
	if got := updated.Annotations[operatorUpdateTimeAnnotation]; got != "preserved-time" {
		t.Fatalf("expected update time to remain unchanged, got %q", got)
	}
}

func assertOperatorVersionAnnotation(t *testing.T, k8sClient client.Client, key client.ObjectKey, object client.Object, preserved string) {
	t.Helper()

	if err := k8sClient.Get(context.Background(), key, object); err != nil {
		t.Fatalf("get %s: %v", key, err)
	}
	annotations := object.GetAnnotations()
	if got := annotations[operatorVersionAnnotation]; got != "test-version" {
		t.Fatalf("expected operator version annotation on %s, got %q", key, got)
	}
	if annotations[operatorUpdateTimeAnnotation] == "" {
		t.Fatalf("expected operator update time annotation on %s", key)
	}
	if preserved != "" && annotations["keep"] != preserved {
		t.Fatalf("expected existing annotation on %s to be preserved", key)
	}
}
