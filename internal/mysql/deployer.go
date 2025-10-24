package mysql

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
)

// Deployer 处理MySQL在Kubernetes中的部署
type Deployer struct {
	client    kubernetes.Interface
	namespace string
}

// NewDeployer 创建新的部署器
func NewDeployer(client kubernetes.Interface, namespace string) *Deployer {
	return &Deployer{
		client:    client,
		namespace: namespace,
	}
}

// EnsureNamespace 确保命名空间存在
func (d *Deployer) EnsureNamespace() error {
	logger.Log.Debugf("Checking namespace: %s", d.namespace)

	// 检查命名空间是否已存在
	_, err := d.client.CoreV1().Namespaces().Get(context.TODO(), d.namespace, metav1.GetOptions{})
	if err == nil {
		logger.Log.Debugf("Namespace %s already exists", d.namespace)
		return nil
	}

	// 命名空间不存在,创建它
	logger.Log.Infof("Creating namespace: %s", d.namespace)

	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: d.namespace,
		},
	}

	_, err = d.client.CoreV1().Namespaces().Create(context.TODO(), ns, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("failed to create namespace %s: %w", d.namespace, err)
	}

	logger.Log.Infof("Namespace %s created successfully", d.namespace)
	return nil
}

// DeployManifest 部署YAML清单
func (d *Deployer) DeployManifest(manifest, component string) error {
	logger.Log.Infof("Deploying %s...", component)

	// 确保命名空间存在
	if err := d.EnsureNamespace(); err != nil {
		return fmt.Errorf("failed to ensure namespace: %w", err)
	}

	// 解析并创建资源
	if err := d.applyYAML(manifest); err != nil {
		return fmt.Errorf("failed to deploy %s: %w", component, err)
	}

	logger.Log.Infof("%s deployed successfully", component)
	return nil
}

// applyYAML 解析YAML内容并使用Kubernetes API创建资源
func (d *Deployer) applyYAML(yamlContent string) error {
	logger.Log.Debugf("Parsing YAML content, length: %d", len(yamlContent))

	// 创建解码器
	decoder := serializer.NewCodecFactory(scheme.Scheme).UniversalDeserializer()

	// 按文档分割YAML内容
	docs := strings.Split(yamlContent, "---")

	resourceCount := 0
	for i, doc := range docs {
		doc = strings.TrimSpace(doc)
		if doc == "" {
			continue
		}

		// 跳过只包含注释的文档
		if !d.hasContent(doc) {
			logger.Log.Debugf("Skipping comment-only document %d", i)
			continue
		}

		logger.Log.Debugf("Parsing YAML document %d", i)

		// 解析YAML文档
		obj, gvk, err := decoder.Decode([]byte(doc), nil, nil)
		if err != nil {
			logger.Log.Errorf("Failed to parse YAML document %d: %v", i, err)
			return fmt.Errorf("failed to parse YAML: %w", err)
		}

		logger.Log.Infof("Successfully parsed resource: %s/%s", gvk.Kind, gvk.Version)

		// 根据对象类型创建资源
		if err := d.createResource(obj, gvk); err != nil {
			return fmt.Errorf("failed to create resource %s: %w", gvk.Kind, err)
		}
		resourceCount++
	}

	logger.Log.Infof("Successfully processed %d resources", resourceCount)
	return nil
}

// hasContent 检查文档是否包含实际内容
func (d *Deployer) hasContent(doc string) bool {
	lines := strings.Split(doc, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			return true
		}
	}
	return false
}

// createResource 根据资源类型创建Kubernetes资源
func (d *Deployer) createResource(obj runtime.Object, gvk *schema.GroupVersionKind) error {
	switch gvk.Kind {
	case "Service":
		service := obj.(*corev1.Service)
		return d.createOrUpdateService(service)
	case "StatefulSet":
		statefulSet := obj.(*appsv1.StatefulSet)
		return d.createOrUpdateStatefulSet(statefulSet)
	case "Job":
		job := obj.(*batchv1.Job)
		return d.createJob(job)
	default:
		logger.Log.Warnf("Unsupported resource type: %s", gvk.Kind)
		return nil
	}
}

// createOrUpdateService 创建或更新Service
func (d *Deployer) createOrUpdateService(service *corev1.Service) error {
	logger.Log.Debugf("Creating Service: %s/%s", service.Namespace, service.Name)

	// 检查Service是否已存在
	existingService, err := d.client.CoreV1().Services(service.Namespace).Get(
		context.TODO(), service.Name, metav1.GetOptions{})
	if err == nil {
		// Service已存在,更新它
		service.ResourceVersion = existingService.ResourceVersion
		service.Spec.ClusterIP = existingService.Spec.ClusterIP // 保持ClusterIP不变
		_, err = d.client.CoreV1().Services(service.Namespace).Update(
			context.TODO(), service, metav1.UpdateOptions{})
		if err != nil {
			return fmt.Errorf("failed to update Service %s: %w", service.Name, err)
		}
		logger.Log.Infof("Service %s/%s updated", service.Namespace, service.Name)
	} else {
		// Service不存在,创建它
		_, err = d.client.CoreV1().Services(service.Namespace).Create(
			context.TODO(), service, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("failed to create Service %s: %w", service.Name, err)
		}
		logger.Log.Infof("Service %s/%s created", service.Namespace, service.Name)
	}

	return nil
}

// createOrUpdateStatefulSet 创建或更新StatefulSet
func (d *Deployer) createOrUpdateStatefulSet(statefulSet *appsv1.StatefulSet) error {
	logger.Log.Debugf("Creating StatefulSet: %s/%s", statefulSet.Namespace, statefulSet.Name)

	// 检查StatefulSet是否已存在
	existingStatefulSet, err := d.client.AppsV1().StatefulSets(statefulSet.Namespace).Get(
		context.TODO(), statefulSet.Name, metav1.GetOptions{})
	if err == nil {
		// StatefulSet已存在,更新它
		statefulSet.ResourceVersion = existingStatefulSet.ResourceVersion
		_, err = d.client.AppsV1().StatefulSets(statefulSet.Namespace).Update(
			context.TODO(), statefulSet, metav1.UpdateOptions{})
		if err != nil {
			return fmt.Errorf("failed to update StatefulSet %s: %w", statefulSet.Name, err)
		}
		logger.Log.Infof("StatefulSet %s/%s updated", statefulSet.Namespace, statefulSet.Name)
	} else {
		// StatefulSet不存在,创建它
		_, err = d.client.AppsV1().StatefulSets(statefulSet.Namespace).Create(
			context.TODO(), statefulSet, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("failed to create StatefulSet %s: %w", statefulSet.Name, err)
		}
		logger.Log.Infof("StatefulSet %s/%s created", statefulSet.Namespace, statefulSet.Name)
	}

	return nil
}

// createJob 创建Job(带时间戳避免冲突)
func (d *Deployer) createJob(job *batchv1.Job) error {
	logger.Log.Debugf("Creating Job: %s/%s", job.Namespace, job.Name)

	// 为Job名称添加时间戳后缀避免冲突
	timestamp := time.Now().Format("20060102-150405")
	originalName := job.Name
	job.Name = fmt.Sprintf("%s-%s", originalName, timestamp)

	_, err := d.client.BatchV1().Jobs(job.Namespace).Create(
		context.TODO(), job, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("failed to create Job %s: %w", job.Name, err)
	}

	logger.Log.Infof("Job %s/%s created", job.Namespace, job.Name)
	return nil
}

// WaitForStatefulSetReady 等待StatefulSet就绪
func (d *Deployer) WaitForStatefulSetReady(name string, timeout time.Duration) error {
	logger.Log.Infof("Waiting for StatefulSet %s to be ready...", name)

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		sts, err := d.client.AppsV1().StatefulSets(d.namespace).Get(
			context.TODO(), name, metav1.GetOptions{})
		if err != nil {
			logger.Log.Debugf("Failed to get StatefulSet %s: %v", name, err)
			time.Sleep(5 * time.Second)
			continue
		}

		// 检查StatefulSet是否就绪
		if sts.Status.ReadyReplicas == *sts.Spec.Replicas {
			logger.Log.Infof("StatefulSet %s is ready", name)
			return nil
		}

		logger.Log.Debugf("StatefulSet %s: %d/%d replicas ready",
			name, sts.Status.ReadyReplicas, *sts.Spec.Replicas)
		time.Sleep(10 * time.Second)
	}

	return fmt.Errorf("timeout waiting for StatefulSet %s to be ready", name)
}

// WaitForJobComplete 等待Job完成
func (d *Deployer) WaitForJobComplete(jobPrefix string, timeout time.Duration) error {
	logger.Log.Infof("Waiting for Job %s to complete...", jobPrefix)

	deadline := time.Now().Add(timeout)
	var lastJobName string

	for time.Now().Before(deadline) {
		// 查找以jobPrefix开头的Job
		jobs, err := d.client.BatchV1().Jobs(d.namespace).List(
			context.TODO(), metav1.ListOptions{})
		if err != nil {
			logger.Log.Debugf("Failed to list Jobs: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}

		// 查找匹配的Job
		var targetJob *batchv1.Job
		for i := range jobs.Items {
			if strings.HasPrefix(jobs.Items[i].Name, jobPrefix) {
				targetJob = &jobs.Items[i]
				lastJobName = targetJob.Name
				break
			}
		}

		if targetJob == nil {
			logger.Log.Debugf("Job with prefix %s not found yet", jobPrefix)
			time.Sleep(5 * time.Second)
			continue
		}

		// 检查Job状态
		if targetJob.Status.Succeeded > 0 {
			logger.Log.Infof("Job %s completed successfully", targetJob.Name)
			return nil
		}

		if targetJob.Status.Failed > 0 {
			return fmt.Errorf("job %s failed", targetJob.Name)
		}

		logger.Log.Debugf("Job %s is still running...", targetJob.Name)
		time.Sleep(10 * time.Second)
	}

	if lastJobName != "" {
		return fmt.Errorf("timeout waiting for Job %s to complete", lastJobName)
	}
	return fmt.Errorf("timeout waiting for Job with prefix %s", jobPrefix)
}

// GetPodsByLabel 获取指定标签的Pod列表
func (d *Deployer) GetPodsByLabel(labelSelector string) (*corev1.PodList, error) {
	return d.client.CoreV1().Pods(d.namespace).List(
		context.TODO(), metav1.ListOptions{
			LabelSelector: labelSelector,
		})
}

// DeleteStatefulSet 删除StatefulSet
func (d *Deployer) DeleteStatefulSet(name string) error {
	logger.Log.Infof("Deleting StatefulSet %s", name)

	err := d.client.AppsV1().StatefulSets(d.namespace).Delete(
		context.TODO(), name, metav1.DeleteOptions{})
	if err != nil {
		return fmt.Errorf("failed to delete StatefulSet %s: %w", name, err)
	}

	logger.Log.Infof("StatefulSet %s deleted", name)
	return nil
}

// DeleteService 删除Service
func (d *Deployer) DeleteService(name string) error {
	logger.Log.Infof("Deleting Service %s", name)

	err := d.client.CoreV1().Services(d.namespace).Delete(
		context.TODO(), name, metav1.DeleteOptions{})
	if err != nil {
		return fmt.Errorf("failed to delete Service %s: %w", name, err)
	}

	logger.Log.Infof("Service %s deleted", name)
	return nil
}
