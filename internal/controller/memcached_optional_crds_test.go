package controller_test

import (
	"context"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	memcachedv1beta1 "github.com/c5c3/memcached-operator/api/v1beta1"
	"github.com/c5c3/memcached-operator/internal/controller"
)

// serviceMonitorNotAvailableMessage is the message of the Degraded condition and of the
// Warning event for an instance whose ServiceMonitor the operator cannot create.
const serviceMonitorNotAvailableMessage = "spec.monitoring.serviceMonitor is set, but the monitoring.coreos.com/v1 ServiceMonitor API " +
	"was not found when the operator started; install the Prometheus Operator CRDs and restart the operator"

// The suite's API server serves every CRD. This one serves only the Memcached CRD and
// runs no webhook, like a cluster without the Prometheus Operator and cert-manager.
var _ = Describe("Manager on a cluster without the optional CRDs", Ordered, func() {
	const (
		timeout  = 20 * time.Second
		interval = 250 * time.Millisecond
	)

	var (
		c           client.Client
		reconciler  *controller.MemcachedReconciler
		managerDone chan struct{}
		monitored   *memcachedv1beta1.Memcached
	)

	// expectWorkload waits for the StatefulSet and the Service of mc and reports one ready
	// replica on the StatefulSet, because no StatefulSet controller runs here.
	expectWorkload := func(mc *memcachedv1beta1.Memcached) {
		GinkgoHelper()
		Eventually(func(g Gomega) {
			g.Expect(c.Get(ctx, client.ObjectKeyFromObject(mc), &corev1.Service{})).To(Succeed())
			sts := &appsv1.StatefulSet{}
			g.Expect(c.Get(ctx, client.ObjectKeyFromObject(mc), sts)).To(Succeed())
			sts.Status.Replicas = 1
			sts.Status.ReadyReplicas = 1
			sts.Status.UpdatedReplicas = 1
			g.Expect(c.Status().Update(ctx, sts)).To(Succeed())
		}, timeout, interval).Should(Succeed())
	}

	// expectCondition waits until mc reports condType with status and reason.
	expectCondition := func(mc *memcachedv1beta1.Memcached, condType string, status metav1.ConditionStatus, reason string) {
		GinkgoHelper()
		Eventually(func(g Gomega) {
			stored := &memcachedv1beta1.Memcached{}
			g.Expect(c.Get(ctx, client.ObjectKeyFromObject(mc), stored)).To(Succeed())
			cond := findCondition(stored.Status.Conditions, condType)
			g.Expect(cond).NotTo(BeNil())
			g.Expect(cond.Status).To(Equal(status))
			g.Expect(cond.Reason).To(Equal(reason))
		}, timeout, interval).Should(Succeed())
	}

	BeforeAll(func() {
		env := &envtest.Environment{
			CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
			ErrorIfCRDPathMissing: true,
			BinaryAssetsDirectory: getFirstFoundEnvTestBinaryDir(),
		}
		// Registered before the start, which can fail with the API server already running.
		DeferCleanup(env.Stop)
		envCfg, err := env.Start()
		Expect(err).NotTo(HaveOccurred())

		c, err = client.New(envCfg, client.Options{Scheme: scheme.Scheme})
		Expect(err).NotTo(HaveOccurred())

		skipNameValidation := true
		mgr, err := ctrl.NewManager(envCfg, ctrl.Options{
			Scheme:                 scheme.Scheme,
			Metrics:                metricsserver.Options{BindAddress: "0"},
			HealthProbeBindAddress: "0",
			// A watch that cannot sync stops the manager after CacheSyncTimeout, which
			// defaults to two minutes.
			Controller: config.Controller{SkipNameValidation: &skipNameValidation, CacheSyncTimeout: 5 * time.Second},
			Cache:      controller.CacheOptions(nil),
		})
		Expect(err).NotTo(HaveOccurred())

		reconciler = &controller.MemcachedReconciler{
			Client:    mgr.GetClient(),
			Scheme:    mgr.GetScheme(),
			Recorder:  mgr.GetEventRecorder("memcached-controller"),
			APIReader: mgr.GetAPIReader(),
		}
		Expect(reconciler.SetupWithManager(mgr)).To(Succeed())

		mgrCtx, stopManager := context.WithCancel(ctx)
		managerDone = make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(managerDone)
			Expect(mgr.Start(mgrCtx)).To(Succeed())
		}()
		// Cleanups run in reverse order. The API server stops after the manager, because
		// the manager's open watches would hold up its shutdown.
		DeferCleanup(func() {
			stopManager()
			Eventually(managerDone, timeout).Should(BeClosed())
		})
	})

	It("does not find the ServiceMonitor API", func() {
		Expect(reconciler.ServiceMonitorAvailable).To(BeFalse())
	})

	It("reconciles an instance without monitoring", func() {
		mc := validMemcached(uniqueName("no-crd-plain"))
		Expect(c.Create(ctx, mc)).To(Succeed())

		expectWorkload(mc)
		expectCondition(mc, controller.ConditionTypeDegraded, metav1.ConditionFalse, controller.ConditionReasonNotDegraded)
	})

	It("reports an instance that requests a ServiceMonitor as Degraded and Ready", func() {
		monitored = validMemcached(uniqueName("no-crd-monitored"))
		monitored.Spec.Monitoring = &memcachedv1beta1.MonitoringSpec{
			Enabled:        true,
			ServiceMonitor: &memcachedv1beta1.ServiceMonitorSpec{},
		}
		Expect(c.Create(ctx, monitored)).To(Succeed())

		expectWorkload(monitored)
		expectCondition(monitored, controller.ConditionTypeDegraded, metav1.ConditionTrue, controller.ConditionReasonServiceMonitorNotAvailable)
		expectCondition(monitored, controller.ConditionTypeReady, metav1.ConditionTrue, controller.ConditionReasonReady)
	})

	It("records a Warning event for that instance", func() {
		Eventually(func(g Gomega) {
			var list eventsv1.EventList
			g.Expect(c.List(ctx, &list, client.InNamespace(monitored.Namespace))).To(Succeed())
			g.Expect(list.Items).To(ContainElement(SatisfyAll(
				HaveField("Regarding.Kind", "Memcached"),
				HaveField("Regarding.Name", monitored.Name),
				HaveField("Type", corev1.EventTypeWarning),
				HaveField("Reason", controller.ConditionReasonServiceMonitorNotAvailable),
				HaveField("Note", serviceMonitorNotAvailableMessage),
			)))
		}, timeout, interval).Should(Succeed())
	})

	It("clears the condition when the instance no longer requests a ServiceMonitor", func() {
		Eventually(func(g Gomega) {
			g.Expect(c.Get(ctx, client.ObjectKeyFromObject(monitored), monitored)).To(Succeed())
			monitored.Spec.Monitoring.ServiceMonitor = nil
			g.Expect(c.Update(ctx, monitored)).To(Succeed())
		}, timeout, interval).Should(Succeed())

		expectCondition(monitored, controller.ConditionTypeDegraded, metav1.ConditionFalse, controller.ConditionReasonNotDegraded)
	})

	It("is still running after these specs", func() {
		Expect(managerDone).NotTo(BeClosed())
	})
})
