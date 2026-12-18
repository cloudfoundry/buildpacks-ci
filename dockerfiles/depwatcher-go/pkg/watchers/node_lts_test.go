package watchers_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/cloudfoundry/buildpacks-ci/depwatcher-go/pkg/watchers"
)

var _ = Describe("NodeLTSWatcher", func() {
	Describe("Check", func() {
		It("returns the LTS line sorted by version", func() {
			client := &MockHTTPClient{
				Responses: map[string]string{
					"https://raw.githubusercontent.com/nodejs/Release/main/schedule.json": `{
						"v22": {
							"start": "2022-10-18",
							"lts": "2024-10-29",
							"maintenance": "2025-10-21",
							"end": "2027-04-30",
							"codename": "Jod"
						}
					}`,
					"https://nodejs.org/dist/index.json": `[
						{"version": "v22.10.0", "date": "2024-10-01", "files": [], "lts": "Jod", "security": false},
						{"version": "v22.2.0", "date": "2024-02-14", "files": [], "lts": "Jod", "security": false},
						{"version": "v22.1.0", "date": "2024-01-12", "files": [], "lts": "Jod", "security": false},
						{"version": "v20.11.0", "date": "2024-01-09", "files": [], "lts": "Iron", "security": false}
					]`,
				},
			}
			watcher := watchers.NewNodeLTSWatcher(client)

			versions, err := watcher.Check()
			Expect(err).NotTo(HaveOccurred())
			var refs []string
			for _, version := range versions {
				refs = append(refs, version.Ref)
			}
			Expect(refs).To(Equal([]string{"22.1.0", "22.2.0", "22.10.0"}))
		})
	})
})
