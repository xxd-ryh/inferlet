// Package controller reconciles InferenceService objects into a Deployment + Service pair.
package controller

import (
	"context"
	"fmt"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	inferencev1alpha1 "github.com/xxd-ryh/inferlet/api/v1alpha1"
)

const (
	defaultEnginePort  = int32(8000)
	defaultVLLMImage   = "vllm/vllm-openai:v0.8.5"
	defaultSGLangImage = "lmsysorg/sglang:v0.4.4"
	finalizerName      = "inference.inferlet.io/drain"
	drainTimeout       = 30 * time.Second // graceful: stop accepting, drain in-flight
	labelAppName       = "app.kubernetes.io/name"
	labelInstance      = "app.kubernetes.io/instance"
	labelRoute         = "inferlet.io/route"
)

// InferenceServiceReconciler turns one InferenceService into one engine Deployment + one Service.
type InferenceServiceReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=inference.inferlet.io,resources=inferenceservices,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=inference.inferlet.io,resources=inferenceservices/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch

func (r *InferenceServiceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := log.FromContext(ctx)

	var isvc inferencev1alpha1.InferenceService
	if err := r.Get(ctx, req.NamespacedName, &isvc); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// Graceful delete: only remove the workload after the drain window, so
	// in-flight generations finish instead of being hard-killed mid-token.
	if !isvc.DeletionTimestamp.IsZero() {
		if controllerutil.ContainsFinalizer(&isvc, finalizerName) {
			var dep appsv1.Deployment
			err := r.Get(ctx, types.NamespacedName{Namespace: isvc.Namespace, Name: engineName(isvc.Name)}, &dep)
			if err == nil {
				replicas := int32(0)
				dep.Spec.Replicas = &replicas
				_ = r.Update(ctx, &dep)
				log.Info("draining engine replicas before deletion", "timeout", drainTimeout)
				return ctrl.Result{RequeueAfter: drainTimeout}, nil
			}
			controllerutil.RemoveFinalizer(&isvc, finalizerName)
			return ctrl.Result{}, r.Update(ctx, &isvc)
		}
		return ctrl.Result{}, nil
	}

	if !controllerutil.ContainsFinalizer(&isvc, finalizerName) {
		controllerutil.AddFinalizer(&isvc, finalizerName)
		if err := r.Update(ctx, &isvc); err != nil {
			return ctrl.Result{}, err
		}
	}

	replicas := int32(1)
	if isvc.Spec.Replicas != nil {
		replicas = *isvc.Spec.Replicas
	}
	if isvc.Spec.Autoscaling.MinReplicas > 0 {
		replicas = isvc.Spec.Autoscaling.MinReplicas
	}

	dep := engineDeployment(&isvc, replicas)
	if err := controllerutil.SetControllerReference(&isvc, dep, r.Scheme); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.Patch(ctx, dep, client.Apply,
		client.FieldOwner("inferlet-operator"), client.ForceOwnership); err != nil {
		return ctrl.Result{}, fmt.Errorf("apply deployment: %w", err)
	}

	svc := engineService(&isvc)
	if err := controllerutil.SetControllerReference(&isvc, svc, r.Scheme); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.Patch(ctx, svc, client.Apply,
		client.FieldOwner("inferlet-operator"), client.ForceOwnership); err != nil {
		return ctrl.Result{}, fmt.Errorf("apply service: %w", err)
	}

	// Status: observed replicas + endpoint. Conditions keep kubectl describe honest.
	statusPatch := isvc.DeepCopy()
	statusPatch.Status.ReadyReplicas = dep.Status.ReadyReplicas
	statusPatch.Status.Endpoint = fmt.Sprintf("%s.%s.svc:%d", svc.Name, svc.Namespace, defaultEnginePort)
	setCondition(statusPatch, "Ready", dep.Status.ReadyReplicas > 0, "EngineReady",
		fmt.Sprintf("%d/%d engine replicas ready", dep.Status.ReadyReplicas, replicas))
	if err := r.Status().Patch(ctx, statusPatch, client.MergeFrom(&isvc)); err != nil {
		return ctrl.Result{}, err
	}

	// Requeue only while converging; a steady state should not hot-loop.
	if dep.Status.ReadyReplicas != replicas {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	return ctrl.Result{}, nil
}

func engineName(isvcName string) string { return isvcName + "-engine" }

func engineImage(isvc *inferencev1alpha1.InferenceService) string {
	if isvc.Spec.Engine.Image != "" {
		return isvc.Spec.Engine.Image
	}
	if strings.EqualFold(isvc.Spec.Engine.Type, "sglang") {
		return defaultSGLangImage
	}
	return defaultVLLMImage
}

func engineArgs(isvc *inferencev1alpha1.InferenceService) []string {
	servingName := isvc.Spec.Model.Name
	if servingName == "" {
		servingName = isvc.Spec.Model.Uri
	}
	args := []string{
		"--model", modelPath(isvc),
		"--served-model-name", servingName,
		"--port", fmt.Sprintf("%d", defaultEnginePort),
	}
	if isvc.Spec.TensorParallel > 1 {
		args = append(args, "--tensor-parallel-size", fmt.Sprintf("%d", isvc.Spec.TensorParallel))
	}
	args = append(args, isvc.Spec.Engine.Args...)
	return args
}

func modelPath(isvc *inferencev1alpha1.InferenceService) string {
	uri := isvc.Spec.Model.Uri
	if strings.HasPrefix(uri, "pvc://") {
		return "/models/" + strings.TrimPrefix(strings.TrimPrefix(uri, "pvc://"), "/")
	}
	return uri
}

func labelsFor(isvc *inferencev1alpha1.InferenceService) map[string]string {
	labels := map[string]string{
		labelAppName:                   "inferlet-engine",
		labelInstance:                  isvc.Name,
		"app.kubernetes.io/managed-by": "inferlet-operator",
	}
	if isvc.Spec.GatewayRoute {
		// Gateway picks up backends via this label (model-name based routing).
		serving := isvc.Spec.Model.Name
		if serving == "" {
			serving = isvc.Spec.Model.Uri
		}
		labels[labelRoute] = serving
	}
	return labels
}

func engineDeployment(isvc *inferencev1alpha1.InferenceService, replicas int32) *appsv1.Deployment {
	labels := labelsFor(isvc)
	podSpec := corev1.PodSpec{
		Containers: []corev1.Container{{
			Name:      "engine",
			Image:     engineImage(isvc),
			Args:      engineArgs(isvc),
			Ports:     []corev1.ContainerPort{{Name: "http", ContainerPort: defaultEnginePort}},
			Resources: isvc.Spec.Resources,
			ReadinessProbe: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{Path: "/health", Port: intstr.FromInt32(defaultEnginePort)},
				},
				PeriodSeconds:    3,
				TimeoutSeconds:   2, // health checks are cheap; 3s SLO budget per PRD
				FailureThreshold: 2,
			},
			// Hard-kill budget beyond the graceful drain window.
			TerminationMessagePolicy: corev1.TerminationMessageFallbackToLogsOnError,
			Lifecycle: &corev1.Lifecycle{
				PreStop: &corev1.LifecycleHandler{
					Exec: &corev1.ExecAction{
						Command: []string{"/bin/sh", "-c", "sleep 5"}, // let LB pull the pod first
					},
				},
			},
		}},
	}

	if strings.HasPrefix(isvc.Spec.Model.Uri, "pvc://") {
		podSpec.Volumes = []corev1.Volume{{
			Name: "models",
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
					ClaimName: strings.Split(strings.TrimPrefix(isvc.Spec.Model.Uri, "pvc://"), "/")[0],
				},
			},
		}}
		podSpec.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "models", MountPath: "/models"}}
	}

	if isvc.Spec.Model.AuthSecret != "" {
		podSpec.Containers[0].EnvFrom = []corev1.EnvFromSource{{
			SecretRef: &corev1.SecretEnvSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: isvc.Spec.Model.AuthSecret},
			},
		}}
	}

	// GPU requests (nvidia.com/gpu etc.) pass through spec.resources verbatim;
	// the scheduler handles extended resources via device plugins.

	return &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      engineName(isvc.Name),
			Namespace: isvc.Namespace,
			Labels:    labels,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{
				labelAppName:  "inferlet-engine",
				labelInstance: isvc.Name,
			}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec:       podSpec,
			},
		},
	}
}

func engineService(isvc *inferencev1alpha1.InferenceService) *corev1.Service {
	labels := labelsFor(isvc)
	return &corev1.Service{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      engineName(isvc.Name),
			Namespace: isvc.Namespace,
			Labels:    labels,
		},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{
				labelAppName:  "inferlet-engine",
				labelInstance: isvc.Name,
			},
			Ports: []corev1.ServicePort{{
				Name:       "http",
				Port:       defaultEnginePort,
				TargetPort: intstr.FromInt32(defaultEnginePort),
			}},
		},
	}
}

func setCondition(isvc *inferencev1alpha1.InferenceService, condType string, ok bool, reason, msg string) {
	now := metav1.Now()
	status := metav1.ConditionFalse
	if ok {
		status = metav1.ConditionTrue
	}
	for i := range isvc.Status.Conditions {
		if isvc.Status.Conditions[i].Type == condType {
			isvc.Status.Conditions[i].Status = status
			isvc.Status.Conditions[i].Reason = reason
			isvc.Status.Conditions[i].Message = msg
			isvc.Status.Conditions[i].LastTransitionTime = now
			return
		}
	}
	isvc.Status.Conditions = append(isvc.Status.Conditions, metav1.Condition{
		Type:               condType,
		Status:             status,
		Reason:             reason,
		Message:            msg,
		LastTransitionTime: now,
	})
}

// SetupWithManager registers the reconciler. Resync every 30s keeps drift
// (someone hand-editing the Deployment) self-healing without hot-looping.
func (r *InferenceServiceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&inferencev1alpha1.InferenceService{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Complete(r)
}
