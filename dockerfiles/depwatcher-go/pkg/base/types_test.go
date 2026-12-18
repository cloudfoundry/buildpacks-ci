package base_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/cloudfoundry/buildpacks-ci/depwatcher-go/pkg/base"
)

var _ = Describe("SortVersions", func() {
	It("orders JEP 322 versions using the shared comparator", func() {
		versions := []base.Internal{
			{Ref: "17.0.20.2"},
			{Ref: "17.0.20"},
			{Ref: "17.0.20.1"},
		}

		Expect(base.SortVersions(versions)).To(Equal([]base.Internal{
			{Ref: "17.0.20"},
			{Ref: "17.0.20.1"},
			{Ref: "17.0.20.2"},
		}))
	})

	It("preserves input order for versions that compare equal", func() {
		versions := []base.Internal{
			{Ref: "1.2"},
			{Ref: "1.2.0"},
			{Ref: "v1.2.3"},
			{Ref: "1.2.3"},
		}

		Expect(base.SortVersions(versions)).To(Equal([]base.Internal{
			{Ref: "1.2"},
			{Ref: "1.2.0"},
			{Ref: "v1.2.3"},
			{Ref: "1.2.3"},
		}))
	})
})
