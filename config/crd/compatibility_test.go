package crd

import (
	"context"
	"reflect"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func TestUpgradeAddsCleanupFieldWithoutReplacingExistingSchema(t *testing.T) {
	resource := schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}
	old := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition",
		"metadata": map[string]interface{}{"name": "rbdcomponents.rainbond.io", "resourceVersion": "10"},
		"spec": map[string]interface{}{"versions": []interface{}{map[string]interface{}{
			"name": "v1alpha1", "served": true, "storage": true,
			"schema": map[string]interface{}{"openAPIV3Schema": map[string]interface{}{
				"type": "object", "properties": map[string]interface{}{"spec": map[string]interface{}{
					"type": "object", "properties": map[string]interface{}{
						"image":       map[string]interface{}{"type": "string", "description": "keep customized description"},
						"customField": map[string]interface{}{"type": "boolean"},
					},
				}},
			}},
		}}},
	}}
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), old)
	if err := EnsureRegistryCoordinationSchema(context.Background(), client); err != nil {
		t.Fatal(err)
	}
	updated, err := client.Resource(resource).Get(context.Background(), old.GetName(), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	versions, _, _ := unstructured.NestedSlice(updated.Object, "spec", "versions")
	properties, _, _ := unstructured.NestedMap(versions[0].(map[string]interface{}), "schema", "openAPIV3Schema", "properties", "spec", "properties")
	field := properties["registryCoordination"].(map[string]interface{})
	if field["type"] != "object" || field["properties"].(map[string]interface{})["image"] == nil {
		t.Fatal("new coordinator settings would still be pruned")
	}
	delete(properties, "registryCoordination")
	if !reflect.DeepEqual(properties, map[string]interface{}{
		"image":       map[string]interface{}{"type": "string", "description": "keep customized description"},
		"customField": map[string]interface{}{"type": "boolean"},
	}) {
		t.Fatal("existing schema was replaced")
	}
	client.ClearActions()
	if err := EnsureRegistryCoordinationSchema(context.Background(), client); err != nil {
		t.Fatal(err)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "get" {
			t.Fatal("an already upgraded schema was changed")
		}
	}
}
