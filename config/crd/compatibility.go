package crd

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/yaml"
)

//go:embed bases/rainbond.io_rbdcomponents.yaml
var componentDefinition []byte

// EnsureRegistryCoordinationSchema adds the cleanup field carried by this
// operator. Existing schemas, versions and custom fields remain authoritative.
func EnsureRegistryCoordinationSchema(ctx context.Context, client dynamic.Interface) error {
	var definition unstructured.Unstructured
	if err := yaml.Unmarshal(componentDefinition, &definition); err != nil {
		return err
	}
	versions, _, err := unstructured.NestedSlice(definition.Object, "spec", "versions")
	if err != nil {
		return err
	}
	var desired map[string]interface{}
	for _, raw := range versions {
		version := raw.(map[string]interface{})
		if version["name"] == "v1alpha1" {
			desired, _, err = unstructured.NestedMap(version, "schema", "openAPIV3Schema", "properties", "spec", "properties", "registryCoordination")
		}
	}
	if err != nil || len(desired) == 0 {
		return fmt.Errorf("operator cleanup schema is unavailable")
	}
	resource := client.Resource(schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"})
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current, err := resource.Get(ctx, "rbdcomponents.rainbond.io", metav1.GetOptions{})
		if err != nil {
			return err
		}
		versions, _, err := unstructured.NestedSlice(current.Object, "spec", "versions")
		if err != nil {
			return err
		}
		found, changed := false, false
		for _, raw := range versions {
			version := raw.(map[string]interface{})
			if version["name"] != "v1alpha1" || version["served"] != true {
				continue
			}
			found = true
			_, exists, err := unstructured.NestedFieldNoCopy(version, "schema", "openAPIV3Schema", "properties", "spec", "properties", "registryCoordination")
			if err != nil {
				return err
			}
			if exists {
				continue
			}
			if err := unstructured.SetNestedMap(version, desired, "schema", "openAPIV3Schema", "properties", "spec", "properties", "registryCoordination"); err != nil {
				return err
			}
			changed = true
		}
		if !found {
			return fmt.Errorf("served RbdComponent v1alpha1 schema is unavailable")
		}
		if !changed {
			return nil
		}
		patch, err := json.Marshal(map[string]interface{}{"metadata": map[string]interface{}{"resourceVersion": current.GetResourceVersion()}, "spec": map[string]interface{}{"versions": versions}})
		if err != nil {
			return err
		}
		_, err = resource.Patch(ctx, current.GetName(), types.MergePatchType, patch, metav1.PatchOptions{})
		return err
	})
}
