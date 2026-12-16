package controller_test

import (
	"context"
	"errors"
	"net/http"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/c5c3/memcached-operator/internal/controller"
)

var _ = Describe("Memcached Controller SetupWithManager", func() {

	Context("When configuring watches (REQ-001, REQ-002, REQ-003, REQ-004, REQ-005)", func() {

		It("should set up the controller and start the manager with watches for owned StatefulSets and Services", func() {
			mgr, err := ctrl.NewManager(cfg, ctrl.Options{
				Scheme:                 scheme.Scheme,
				Metrics:                metricsserver.Options{BindAddress: "0"},
				HealthProbeBindAddress: "0",
			})
			Expect(err).NotTo(HaveOccurred())

			reconciler := &controller.MemcachedReconciler{
				Client: mgr.GetClient(),
				Scheme: mgr.GetScheme(),
			}
			err = reconciler.SetupWithManager(mgr)
			Expect(err).NotTo(HaveOccurred())
			// A reconciler built without an APIReader gets the manager's.
			Expect(reconciler.APIReader).NotTo(BeNil())
			// The suite installs the cert-manager Certificate CRD.
			Expect(reconciler.CertManagerAvailable).To(BeTrue())
			// It installs the ServiceMonitor CRD, too.
			Expect(reconciler.ServiceMonitorAvailable).To(BeTrue())

			// Starting the manager validates that all watches are properly
			// registered and the informers can be created for the watched types
			// (Memcached CR, StatefulSets, Services).
			mgrCtx, mgrCancel := context.WithCancel(context.Background())
			go func() {
				defer GinkgoRecover()
				err := mgr.Start(mgrCtx)
				Expect(err).NotTo(HaveOccurred())
			}()

			// Allow the manager to start and register informers.
			Eventually(func() bool {
				return mgr.GetCache().WaitForCacheSync(mgrCtx)
			}, 10*time.Second, 250*time.Millisecond).Should(BeTrue())

			mgrCancel()
		})

		It("should return the error of the cert-manager Certificate API lookup", func() {
			lookupErr := errors.New("discovery is down")
			mgr, err := ctrl.NewManager(cfg, ctrl.Options{
				Scheme:                 scheme.Scheme,
				Metrics:                metricsserver.Options{BindAddress: "0"},
				HealthProbeBindAddress: "0",
				MapperProvider: func(*rest.Config, *http.Client) (meta.RESTMapper, error) {
					return failingRESTMapper{group: testCertificateGVK.Group, err: lookupErr}, nil
				},
			})
			Expect(err).NotTo(HaveOccurred())

			reconciler := &controller.MemcachedReconciler{
				Client: mgr.GetClient(),
				Scheme: mgr.GetScheme(),
			}
			err = reconciler.SetupWithManager(mgr)
			Expect(err).To(MatchError(lookupErr))
			Expect(err.Error()).To(Equal("checking for the cert-manager Certificate API: discovery is down"))
		})

		It("should return the error of the ServiceMonitor API lookup", func() {
			lookupErr := errors.New("discovery is down")
			mgr, err := ctrl.NewManager(cfg, ctrl.Options{
				Scheme:                 scheme.Scheme,
				Metrics:                metricsserver.Options{BindAddress: "0"},
				HealthProbeBindAddress: "0",
				MapperProvider: func(c *rest.Config, httpClient *http.Client) (meta.RESTMapper, error) {
					mapper, err := apiutil.NewDynamicRESTMapper(c, httpClient)
					return failingRESTMapper{RESTMapper: mapper, group: monitoringv1.SchemeGroupVersion.Group, err: lookupErr}, err
				},
			})
			Expect(err).NotTo(HaveOccurred())

			reconciler := &controller.MemcachedReconciler{
				Client: mgr.GetClient(),
				Scheme: mgr.GetScheme(),
			}
			err = reconciler.SetupWithManager(mgr)
			Expect(err).To(MatchError(lookupErr))
			Expect(err.Error()).To(Equal("checking for the ServiceMonitor API: discovery is down"))
		})
	})
})

// failingRESTMapper is a RESTMapper whose RESTMapping returns err for the kinds of group.
type failingRESTMapper struct {
	meta.RESTMapper
	group string
	err   error
}

func (m failingRESTMapper) RESTMapping(gk schema.GroupKind, versions ...string) (*meta.RESTMapping, error) {
	if gk.Group == m.group {
		return nil, m.err
	}
	return m.RESTMapper.RESTMapping(gk, versions...)
}
