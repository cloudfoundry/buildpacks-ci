package watchers_test

import (
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/cloudfoundry/buildpacks-ci/depwatcher-go/pkg/watchers"
)

var _ = Describe("ZuluWatcher", func() {
	var (
		client  *MockHTTPClient
		watcher *watchers.ZuluWatcher
	)

	BeforeEach(func() {
		client = &MockHTTPClient{}
	})

	Describe("Check", func() {
		Context("when the API returns valid release data", func() {
			It("returns the version", func() {
				client.Response = `[{
					"java_version": [8, 0, 302],
					"download_url": "https://cdn.azul.com/zulu/bin/zulu8.56.0.21-ca-jdk8.0.302-linux_x64.tar.gz",
					"name": "zulu8.56.0.21-ca-jdk8.0.302-linux_x64.tar.gz",
					"latest": true
				}]`
				watcher = watchers.NewZuluWatcher(client, "8", "jdk")

				versions, err := watcher.Check()
				Expect(err).NotTo(HaveOccurred())
				Expect(versions).To(HaveLen(1))
				Expect(versions[0].Ref).To(Equal("8.0.302"))
			})

			It("drops trailing zero fields", func() {
				client.Response = `[{
					"java_version": [17, 0, 20, 0],
					"name": "zulu17.68.17-ca-jre17.0.20-linux_x64.tar.gz"
				}]`
				watcher = watchers.NewZuluWatcher(client, "17", "jre")

				versions, err := watcher.Check()
				Expect(err).NotTo(HaveOccurred())
				Expect(versions[0].Ref).To(Equal("17.0.20"))
			})
		})

		Context("when version is not specified (latest-line check)", func() {
			It("returns all available major-version lines in sorted order", func() {
				client.Response = `[
					{
						"java_version": [17, 0, 20, 2],
						"name": "zulu17.68.204-ca-jre17.0.20.2-linux_x64.tar.gz"
					},
					{
						"java_version": [21, 0, 1],
						"name": "zulu21.1.1-ca-jre21.0.1-linux_x64.tar.gz"
					},
					{
						"java_version": [8, 0, 302],
						"name": "zulu8.56.0.21-ca-jre8.0.302-linux_x64.tar.gz"
					},
					{
						"java_version": [17, 0, 20],
						"name": "zulu17.68.17-ca-jre17.0.20-linux_x64.tar.gz"
					},
					{
						"java_version": [11, 0, 12],
						"name": "zulu11.50.19-ca-jre11.0.12-linux_x64.tar.gz"
					},
					{
						"java_version": [17, 0, 20, 1],
						"name": "zulu17.68.203-ca-jre17.0.20.1-linux_x64.tar.gz"
					},
					{
						"java_version": [29, 0, 1],
						"name": "zulu29.1.1-ca-jre29.0.1-linux_x64.tar.gz"
					},
					{
						"java_version": [25, 0, 1],
						"name": "zulu25.1.1-ca-jre25.0.1-linux_x64.tar.gz"
					}
				]`
				watcher = watchers.NewZuluWatcher(client, "", "jre")

				versions, err := watcher.Check()
				Expect(err).NotTo(HaveOccurred())
				var refs []string
				for _, version := range versions {
					refs = append(refs, version.Ref)
				}
				Expect(refs).To(Equal([]string{"8.0.302", "11.0.12", "17.0.20.2", "21.0.1", "25.0.1", "29.0.1"}))
			})
		})

		Context("when the latest release is a monthly patch release", func() {
			It("returns the 4-part version", func() {
				client.Response = `[
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-crac-jre17.0.20.1-linux_x64.tar.gz",
						"name": "zulu17.68.203-ca-crac-jre17.0.20.1-linux_x64.tar.gz",
						"latest": true
					},
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-fx-jre17.0.20.1-linux_x64.tar.gz",
						"name": "zulu17.68.203-ca-fx-jre17.0.20.1-linux_x64.tar.gz",
						"latest": true
					},
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-jre17.0.20.1-linux_musl_x64.tar.gz",
						"name": "zulu17.68.203-ca-jre17.0.20.1-linux_musl_x64.tar.gz",
						"latest": true
					},
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-jre17.0.20.1-linux_x64.tar.gz",
						"name": "zulu17.68.203-ca-jre17.0.20.1-linux_x64.tar.gz",
						"latest": true
					}
				]`
				watcher = watchers.NewZuluWatcher(client, "17", "jre")

				versions, err := watcher.Check()
				Expect(err).NotTo(HaveOccurred())
				Expect(versions).To(HaveLen(1))
				Expect(versions[0].Ref).To(Equal("17.0.20.1"))
			})

			It("includes it in the latest-line check", func() {
				client.Response = `[
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-crac-jre17.0.20.1-linux_x64.tar.gz",
						"name": "zulu17.68.203-ca-crac-jre17.0.20.1-linux_x64.tar.gz",
						"latest": true
					},
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-fx-jre17.0.20.1-linux_x64.tar.gz",
						"name": "zulu17.68.203-ca-fx-jre17.0.20.1-linux_x64.tar.gz",
						"latest": true
					},
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-jre17.0.20.1-linux_musl_x64.tar.gz",
						"name": "zulu17.68.203-ca-jre17.0.20.1-linux_musl_x64.tar.gz",
						"latest": true
					},
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-jre17.0.20.1-linux_x64.tar.gz",
						"name": "zulu17.68.203-ca-jre17.0.20.1-linux_x64.tar.gz",
						"latest": true
					}
				]`
				watcher = watchers.NewZuluWatcher(client, "", "jre")

				versions, err := watcher.Check()
				Expect(err).NotTo(HaveOccurred())
				Expect(versions).To(HaveLen(1))
				Expect(versions[0].Ref).To(Equal("17.0.20.1"))
			})

			It("ignores CRaC and FX versions in the latest-line check", func() {
				client.Response = `[
					{
						"java_version": [17, 0, 21],
						"name": "zulu17.70.1-ca-crac-jre17.0.21-linux_x64.tar.gz"
					},
					{
						"java_version": [17, 0, 21],
						"name": "zulu17.70.1-ca-fx-jre17.0.21-linux_x64.tar.gz"
					},
					{
						"java_version": [17, 0, 20, 1],
						"name": "zulu17.68.203-ca-jre17.0.20.1-linux_x64.tar.gz"
					}
				]`
				watcher = watchers.NewZuluWatcher(client, "", "jre")

				versions, err := watcher.Check()
				Expect(err).NotTo(HaveOccurred())
				Expect(versions).To(HaveLen(1))
				Expect(versions[0].Ref).To(Equal("17.0.20.1"))
			})
		})

		Context("when type is missing", func() {
			It("returns an error", func() {
				watcher = watchers.NewZuluWatcher(client, "8", "")

				_, err := watcher.Check()
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("type must be specified"))
			})
		})

		Context("when version has invalid number of components", func() {
			It("returns an error", func() {
				client.Response = `[{
					"java_version": [8, 0],
					"download_url": "https://cdn.azul.com/zulu/bin/zulu8.56.0.21-ca-jdk8.0.302-linux_x64.tar.gz",
					"name": "zulu8.56.0.21-ca-jdk8.0.302-linux_x64.tar.gz",
					"latest": true
				}]`
				watcher = watchers.NewZuluWatcher(client, "8", "jdk")

				_, err := watcher.Check()
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("version must have three components"))
			})
		})

		Context("when the API lists only CRaC, FX and musl packages", func() {
			It("returns no versions instead of a non-standard package", func() {
				client.Response = `[
					{
						"java_version": [17, 0, 21],
						"name": "zulu17.70.1-ca-crac-jre17.0.21-linux_x64.tar.gz"
					},
					{
						"java_version": [17, 0, 21],
						"name": "zulu17.70.1-ca-fx-jre17.0.21-linux_x64.tar.gz"
					},
					{
						"java_version": [17, 0, 21],
						"name": "zulu17.70.1-ca-jre17.0.21-linux_musl_x64.tar.gz"
					}
				]`
				watcher = watchers.NewZuluWatcher(client, "17", "jre")

				versions, err := watcher.Check()
				Expect(err).NotTo(HaveOccurred())
				Expect(versions).To(BeEmpty())
			})

			It("logs a warning to stderr", func() {
				client.Response = `[{
					"java_version": [17, 0, 21],
					"name": "zulu17.70.1-ca-crac-jre17.0.21-linux_x64.tar.gz"
				}]`
				watcher = watchers.NewZuluWatcher(client, "17", "jre")

				stderr, err := os.CreateTemp("", "stderr")
				Expect(err).NotTo(HaveOccurred())
				defer os.Remove(stderr.Name())
				orig := os.Stderr
				os.Stderr = stderr
				defer func() { os.Stderr = orig }()

				_, err = watcher.Check()
				Expect(err).NotTo(HaveOccurred())
				Expect(os.ReadFile(stderr.Name())).To(ContainSubstring(
					"warning: no standard linux_x64 package found for java_version=17, package_type=jre"))
			})
		})
	})

	Describe("In", func() {
		Context("when version matches", func() {
			It("returns the release details", func() {
				client.Response = `[{
					"java_version": [8, 0, 302],
					"download_url": "https://cdn.azul.com/zulu/bin/zulu8.56.0.21-ca-jdk8.0.302-linux_x64.tar.gz",
					"name": "zulu8.56.0.21-ca-jdk8.0.302-linux_x64.tar.gz",
					"latest": true
				}]`
				watcher = watchers.NewZuluWatcher(client, "8", "jdk")

				release, err := watcher.In("8.0.302")
				Expect(err).NotTo(HaveOccurred())
				Expect(release.Ref).To(Equal("8.0.302"))
				Expect(release.URL).To(Equal("https://cdn.azul.com/zulu/bin/zulu8.56.0.21-ca-jdk8.0.302-linux_x64.tar.gz"))
			})
		})

		Context("when the API lists CRaC and FX packages before the standard package", func() {
			It("returns the standard package", func() {
				client.Response = `[
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-crac-jre17.0.20.1-linux_x64.tar.gz",
						"name": "zulu17.68.203-ca-crac-jre17.0.20.1-linux_x64.tar.gz",
						"latest": true
					},
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-fx-jre17.0.20.1-linux_x64.tar.gz",
						"name": "zulu17.68.203-ca-fx-jre17.0.20.1-linux_x64.tar.gz",
						"latest": true
					},
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-jre17.0.20.1-linux_musl_x64.tar.gz",
						"name": "zulu17.68.203-ca-jre17.0.20.1-linux_musl_x64.tar.gz",
						"latest": true
					},
					{
						"java_version": [17, 0, 20, 1],
						"download_url": "https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-jre17.0.20.1-linux_x64.tar.gz",
						"name": "zulu17.68.203-ca-jre17.0.20.1-linux_x64.tar.gz",
						"latest": true
					}
				]`
				watcher = watchers.NewZuluWatcher(client, "17", "jre")

				release, err := watcher.In("17.0.20.1")
				Expect(err).NotTo(HaveOccurred())
				Expect(release.Ref).To(Equal("17.0.20.1"))
				Expect(release.URL).To(Equal("https://cdn.azul.com/zulu/bin/zulu17.68.203-ca-jre17.0.20.1-linux_x64.tar.gz"))
			})
		})

		Context("when the API lists only CRaC, FX and musl packages", func() {
			It("returns an error instead of a non-standard package", func() {
				client.Response = `[
					{
						"java_version": [17, 0, 21],
						"name": "zulu17.70.1-ca-crac-jre17.0.21-linux_x64.tar.gz"
					},
					{
						"java_version": [17, 0, 21],
						"name": "zulu17.70.1-ca-fx-jre17.0.21-linux_x64.tar.gz"
					},
					{
						"java_version": [17, 0, 21],
						"name": "zulu17.70.1-ca-jre17.0.21-linux_musl_x64.tar.gz"
					}
				]`
				watcher = watchers.NewZuluWatcher(client, "17", "jre")

				_, err := watcher.In("17.0.21")
				Expect(err).To(MatchError(ContainSubstring("no standard linux_x64 package")))
			})
		})

		Context("when version does not match", func() {
			It("returns an error", func() {
				client.Response = `[{
					"java_version": [8, 0, 302],
					"download_url": "https://cdn.azul.com/zulu/bin/zulu8.56.0.21-ca-jdk8.0.302-linux_x64.tar.gz",
					"name": "zulu8.56.0.21-ca-jdk8.0.302-linux_x64.tar.gz",
					"latest": true
				}]`
				watcher = watchers.NewZuluWatcher(client, "8", "jdk")

				_, err := watcher.In("8.0.999")
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("version mismatch"))
			})
		})
	})
})
