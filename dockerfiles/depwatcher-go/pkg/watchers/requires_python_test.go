package watchers_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/cloudfoundry/buildpacks-ci/depwatcher-go/pkg/watchers"
)

var _ = Describe("RequiresPython", func() {
	Describe("Permits", func() {
		DescribeTable("evaluates comparator clauses",
			func(marker, target string, expected bool) {
				rp, err := watchers.ParseRequiresPython(marker)
				Expect(err).NotTo(HaveOccurred())
				permits, err := rp.Permits(target)
				Expect(err).NotTo(HaveOccurred())
				Expect(permits).To(Equal(expected),
					"marker=%q target=%q", marker, target)
			},

			// empty marker: no constraint
			Entry("empty marker permits any version", "", "3.10", true),
			Entry("whitespace-only marker permits any version", "   ", "3.12", true),

			// >= and >
			Entry(">=3.11 excludes 3.10", ">=3.11", "3.10", false),
			Entry(">=3.11 permits 3.11", ">=3.11", "3.11", true),
			Entry(">=3.11 permits 3.12", ">=3.11", "3.12", true),
			Entry(">=3.10 permits 3.10", ">=3.10", "3.10", true),
			Entry(">=3.10 permits 3.10.4", ">=3.10", "3.10.4", true),
			Entry(">3.10 excludes 3.10", ">3.10", "3.10", false),
			Entry(">3.10 permits 3.10.1", ">3.10", "3.10.1", true),

			// <= and <
			Entry("<=3.12 permits 3.12", "<=3.12", "3.12", true),
			Entry("<=3.12 excludes 3.13", "<=3.12", "3.13", false),
			Entry("<3.13 excludes 3.13", "<3.13", "3.13", false),
			Entry("<3.13 permits 3.12", "<3.13", "3.12", true),

			// combined clauses are AND-joined
			Entry(">=3.10,<3.13 permits 3.12", ">=3.10,<3.13", "3.12", true),
			Entry(">=3.10,<3.13 excludes 3.13", ">=3.10,<3.13", "3.13", false),
			Entry(">=3.10,<3.13 excludes 3.9", ">=3.10,<3.13", "3.9", false),

			// ~= compatible release
			Entry("~=3.10 permits 3.10", "~=3.10", "3.10", true),
			Entry("~=3.10 permits 3.11", "~=3.10", "3.11", true),
			Entry("~=3.10 excludes 4.0", "~=3.10", "4.0", false),
			Entry("~=3.10 excludes 3.9", "~=3.10", "3.9", false),
			Entry("~=3.10.4 permits 3.10.5", "~=3.10.4", "3.10.5", true),
			Entry("~=3.10.4 excludes 3.11.0", "~=3.10.4", "3.11.0", false),

			// ==X.Y and ==X.Y.*
			Entry("==3.10 permits exactly 3.10", "==3.10", "3.10", true),
			Entry("==3.10 excludes 3.10.1", "==3.10", "3.10.1", false),
			Entry("==3.10.* permits 3.10", "==3.10.*", "3.10", true),
			Entry("==3.10.* permits 3.10.5", "==3.10.*", "3.10.5", true),
			Entry("==3.10.* excludes 3.11", "==3.10.*", "3.11", false),

			// !=X.Y and !=X.Y.*
			Entry("!=3.11 permits 3.10", "!=3.11", "3.10", true),
			Entry("!=3.11 excludes 3.11", "!=3.11", "3.11", false),
			Entry("!=3.11.* excludes 3.11", "!=3.11.*", "3.11", false),
			Entry("!=3.11.* excludes 3.11.4", "!=3.11.*", "3.11.4", false),
			Entry("!=3.11.* permits 3.10", "!=3.11.*", "3.10", true),
			Entry("!=3.11.* permits 3.12", "!=3.11.*", "3.12", true),
		)

		It("nil receiver permits everything", func() {
			var rp *watchers.RequiresPython
			permits, err := rp.Permits("3.10")
			Expect(err).NotTo(HaveOccurred())
			Expect(permits).To(BeTrue())
		})

		It("returns an error when the target is unparseable", func() {
			rp, err := watchers.ParseRequiresPython(">=3.11")
			Expect(err).NotTo(HaveOccurred())
			_, err = rp.Permits("not-a-version")
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("ParseRequiresPython", func() {
		It("returns an error on completely unparseable input", func() {
			_, err := watchers.ParseRequiresPython("garbage")
			Expect(err).To(HaveOccurred())
		})

		It("rejects a wildcard outside the final segment", func() {
			_, err := watchers.ParseRequiresPython("==3.*.5")
			Expect(err).To(HaveOccurred())
		})

		It("rejects a wildcard with a range operator", func() {
			_, err := watchers.ParseRequiresPython(">=3.11.*")
			Expect(err).To(HaveOccurred())
		})

		It("rejects an empty version after an operator", func() {
			_, err := watchers.ParseRequiresPython(">=")
			Expect(err).To(HaveOccurred())
		})

		It("rejects ~= with a single-segment version", func() {
			_, err := watchers.ParseRequiresPython("~=3")
			Expect(err).To(HaveOccurred())
		})

		It("preserves the raw marker text via String()", func() {
			rp, err := watchers.ParseRequiresPython(">=3.10, <3.13")
			Expect(err).NotTo(HaveOccurred())
			Expect(rp.String()).To(Equal(">=3.10, <3.13"))
		})

		It("returns nil for an empty marker", func() {
			rp, err := watchers.ParseRequiresPython("")
			Expect(err).NotTo(HaveOccurred())
			Expect(rp).To(BeNil())
		})
	})
})
