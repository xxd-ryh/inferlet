// Package v1alpha1 contains API Schema definitions for the inference v1alpha1 API group.
package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ModelSource describes where the model weights come from and how it is served.
type ModelSource struct {
	// Uri is the model location: an HF hub id (e.g. "Qwen/Qwen2.5-0.5B-Instruct")
	// or a PVC path (e.g. "pvc://model-weights/qwen2.5").
	// +kubebuilder:validation:Required
	Uri string `json:"uri"`

	// Name is the public serving name clients use in OpenAI requests.
	// Defaults to the Uri.
	// +optional
	Name string `json:"name,omitempty"`

	// AuthSecret references a K8s Secret holding HF_TOKEN or registry creds.
	// The secret is mounted as env, never logged.
	// +optional
	AuthSecret string `json:"authSecret,omitempty"`
}

// EngineSpec configures the inference engine runtime.
type EngineSpec struct {
	// Type selects the engine: "vllm" (default) or "sglang".
	// +kubebuilder:validation:Enum=vllm;sglang
	// +optional
	Type string `json:"type,omitempty"`

	// Image overrides the default engine image.
	// +optional
	Image string `json:"image,omitempty"`

	// Args are appended verbatim to the engine launch command.
	// +optional
	Args []string `json:"args,omitempty"`
}

// AutoscalingSpec defines SLO-driven autoscaling bounds.
// inferlet scales on queue depth / request latency (P1), never raw GPU utilization.
type AutoscalingSpec struct {
	// +optional
	MinReplicas int32 `json:"minReplicas,omitempty"`

	// +optional
	MaxReplicas int32 `json:"maxReplicas,omitempty"`

	// TargetQueueDepth is the per-replica pending-request budget that
	// triggers scale-out when exceeded.
	// +optional
	TargetQueueDepth int32 `json:"targetQueueDepth,omitempty"`
}

// InferenceServiceSpec is the desired state of a declarative LLM serving endpoint.
type InferenceServiceSpec struct {
	// +kubebuilder:validation:Required
	Model ModelSource `json:"model"`

	// Replicas is the static replica count when autoscaling is disabled.
	// +optional
	Replicas *int32 `json:"replicas,omitempty"`

	// +optional
	Autoscaling AutoscalingSpec `json:"autoscaling,omitempty"`

	// +optional
	Engine EngineSpec `json:"engine,omitempty"`

	// Resources for the engine pod (GPU requests go here).
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`

	// TensorParallel sets TP degree passed to the engine (e.g. 8 for 8-GPU shard).
	// +optional
	TensorParallel int32 `json:"tensorParallel,omitempty"`

	// GatewayRoute registers this service in the inferlet-gateway router table.
	// +optional
	GatewayRoute bool `json:"gatewayRoute,omitempty"`
}

// InferenceServiceStatus is the observed state.
type InferenceServiceStatus struct {
	// +optional
	ReadyReplicas int32 `json:"readyReplicas,omitempty"`

	// Endpoint is the in-cluster address serving the OpenAI-compatible API.
	// +optional
	Endpoint string `json:"endpoint,omitempty"`

	// PrefixCacheHits / PrefixCacheMisses mirror gateway metrics for this model,
	// making cache affinity gains visible in kubectl describe.
	// +optional
	PrefixCacheHits int64 `json:"prefixCacheHits,omitempty"`

	// +optional
	PrefixCacheMisses int64 `json:"prefixCacheMisses,omitempty"`

	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.readyReplicas`
// +kubebuilder:printcolumn:name="Model",type=string,JSONPath=`.spec.model.uri`
// +kubebuilder:printcolumn:name="Endpoint",type=string,JSONPath=`.status.endpoint`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// InferenceService is the Schema for an LLM serving endpoint: one YAML, one OpenAI-compatible service.
type InferenceService struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   InferenceServiceSpec   `json:"spec,omitempty"`
	Status InferenceServiceStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// InferenceServiceList contains a list of InferenceService.
type InferenceServiceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []InferenceService `json:"items"`
}

func init() {
	SchemeBuilder.Register(&InferenceService{}, &InferenceServiceList{})
}
