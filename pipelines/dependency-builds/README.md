# dependency-builds pipeline

This pipeline monitors upstream sources for new dependency versions, builds stack-specific
or stack-agnostic binaries, and opens pull requests against the affected buildpacks to update
their `manifest.yml`.

The pipeline is defined in `pipeline.yml` (ytt template) and driven entirely by `config.yml`
(ytt data-values). Rendering and deploying is done via `./bin/update-pipelines -p dependency-builds`.

---

## config.yml reference

### `buildpacks`

Optional per-buildpack overrides. Currently only used to set a non-default Git branch for
a buildpack repository.

```yaml
buildpacks:
  java:
    branch: main
```

If a buildpack is not listed here, the pipeline defaults to `master`.

---

### `build_stacks`

The list of Linux stacks for which native binaries are built.

```yaml
build_stacks: [ 'cflinuxfs4', 'cflinuxfs5' ]
```

Every dependency is built for **all stacks** in this list by default unless `any_stack: true`
is set (one build shared across all stacks) or `skip_lines` excludes specific version lines
from a stack.

Adding a new stack here is sufficient to pick it up across all dependencies — no per-dependency
changes are needed unless a dependency needs to explicitly skip that stack (see `skip_lines`).

---

### `windows_stacks`

Stacks treated as Windows targets. Only used by the `hwc` dependency, which overrides all
other stack logic and builds exclusively for these stacks.

```yaml
windows_stacks: [ 'windows' ]
```

---

### `dependencies`

The main map of all dependencies the pipeline manages. Each entry supports the following fields:

---

#### `buildpacks` *(required)*

Which buildpacks consume this dependency, and which version lines to track per buildpack.
A dependency can be consumed by multiple buildpacks, each with its own set of version lines.

```yaml
buildpacks:
  nodejs:
    lines:
      - line: 20.X.X
        deprecation_date: 2026-04-30
        link: https://github.com/nodejs/Release
      - line: 22.X.X
        deprecation_date: 2027-04-30
        link: https://github.com/nodejs/Release
    removal_strategy: keep_latest_released
  ruby:
    lines:
      - line: node-lts
```

**`line`** — version line pattern. Supported formats:
- `X.X.X` — patch-level tracking (e.g. `3.2.X`)
- `X.X` — minor-level tracking (e.g. `8.X.X`)
- `latest` — always track the single latest version
- named lines — e.g. `node-lts`

**`deprecation_date`** — when this version line reaches end of life. Written to the buildpack
manifest's `dependency_deprecation_dates`, where the buildpack's `dependency-deprecation-reminder`
GitHub Actions workflow picks it up to open issues warning that the line is approaching EOL.
Set to `""` if unknown or not applicable.

**`link`** — URL to the upstream EOL policy page. Included in deprecation notices.

**`match`** — optional regex used to filter versions within a line. Used by PHP where the
version filter alone is not precise enough.

```yaml
- line: 8.1.X
  match: 8.1.\d+
```

**`removal_strategy`** — how old versions of this dependency are pruned from the buildpack
manifest when a new version is added. Set per buildpack, since different buildpacks may have
different retention policies for the same dependency.

| Value | Behaviour |
|---|---|
| `remove_all` *(default)* | Remove all older versions in the same line |
| `keep_latest_released` | Keep one version from the latest released buildpack as a rollback safety net |
| `keep_all` | Never remove old versions |

**`skip_stacks`** — optional list of stacks that must not receive updates for this dependency
in this buildpack. Existing entries for those stacks are preserved. Other buildpacks and the
shared dependency build are unaffected. Each stack must be listed in `build_stacks` or
`windows_stacks`.

```yaml
buildpacks:
  ruby:
    lines:
      - line: 21.X.X
    skip_stacks: [ 'cflinuxfs4' ]
```

---

#### `versions_to_keep`

How many versions of this dependency to retain in the buildpack manifest per stack entry.
Works in conjunction with `removal_strategy` — once the strategy decides which versions are
candidates for removal, `versions_to_keep` sets the maximum number to retain.

```yaml
versions_to_keep: 2   # keep the two most recent versions
versions_to_keep: 1   # keep only the latest version
```

---

#### `source_type`

The depwatcher resource type used to watch for new upstream versions. This maps directly to
the `type` field of the depwatcher Concourse resource. Defaults to the dependency name if omitted.

| Value | Used for |
|---|---|
| `github_releases` | Dependencies released via GitHub releases |
| `github_tags` | Dependencies versioned via Git tags |
| `rubygems` | RubyGems packages |
| `rubygems_cli` | RubyGems CLI tool |
| `npm` | npm packages |
| `pypi` | Python packages on PyPI |
| `node` | Node.js releases |
| `php` | PHP releases |
| `nginx` | nginx releases |
| `jruby` | JRuby releases |
| `appd_agent` | AppDynamics agent |
| `appdynamics` | AppDynamics Java agent |
| `liberica` | BellSoft Liberica JDK/JRE |
| `zulu` | Azul Zulu JDK/JRE |
| `skywalking` | Apache SkyWalking agent |
| `jprofiler` | JProfiler profiler |
| `yourkit` | YourKit profiler |
| `tomcat` | Apache Tomcat |

---

#### `source_params`

Extra parameters passed to the depwatcher resource for version discovery. Each entry is a
`key: value` string.

```yaml
source_params:
  - 'repo: cloudfoundry/hwc'
  - 'extension: .tar.gz'
  - 'fetch_source: true'
  - 'tag_regex: ^[0-9]+\.[0-9]+$'
  - 'glob: *jre-*_linux-x64_bin.tar.gz'
  - 'uri: https://archive.apache.org/dist/tomcat'
```

---

#### `any_stack`

When `true`, the dependency is compiled once and the resulting binary is compatible with all
stacks in `build_stacks`. The build runs on the cflinuxfs4 image and the artifact is tagged
`any-stack` rather than a specific stack name.

Use this for dependencies that are not OS-native — JVM-based tools, pre-built upstream
binaries, pure interpreted packages (pip, npm, rubygems), etc.

```yaml
any_stack: true   # one build, shared across all stacks
any_stack: false  # one build per stack in build_stacks (default)
```

When `false` or omitted, a separate native binary is compiled for each stack in `build_stacks`.

---

#### `skip_lines`

Prevents specific version lines from being built or written into the manifest for a given
stack. Use this when a version line is known to be incompatible with a particular stack OS.

```yaml
skip_lines:
  cflinuxfs4: [ '2.7.X', '3.0.X' ]
  cflinuxfs5: [ '2.7.X' ]
```

Version lines listed here are excluded from stack-specific builds and are not added
to the buildpack manifest for that stack. Any-stack builds are still shared. This applies
to every buildpack using the dependency; use `buildpacks.<name>.skip_stacks` for a
buildpack-specific restriction. Lines not listed are unaffected.

A version line listed under `skip_lines` that is no longer present in the active `lines:`
list has no runtime effect but should be kept as documentation explaining why that line was
never supported on that stack.

---

#### `mixins`

Stack-specific OS packages that the built binary depends on at runtime. Written into the
manifest entry so the buildpack knows which system libraries to request.

```yaml
mixins:
  'io.buildpacks.stacks.bionic':
    - libargon2-0
    - libcurl4
    - libxml2
```

---

#### `monitored_deps`

Additional depwatcher sources that trigger a rebuild of this dependency when they publish a
new version. Used when a dependency bundles sub-dependencies that must be kept current.

```yaml
monitored_deps:
  - rserve
  - forecast
  - shiny
  - plumber
```

Each entry must have a corresponding `source-{name}-latest` depwatcher resource registered.

---

#### `third_party_hosted`

When `true`, the built binary is not uploaded to the buildpacks S3 bucket. The artifact URL
points to the upstream host instead. Only the build metadata (`.json`) is pushed to the
builds repository.

```yaml
third_party_hosted: true
```

---

#### `copy-stacks`

After a build, copy the artifact to additional stacks without rebuilding. Useful when a
binary built for one stack is compatible with another but needs a separate manifest entry.

```yaml
copy-stacks:
  - cflinuxfs5
```

---

### `skip_deprecation_check`

Dependencies listed here are excluded from the EOL date validation job. Add a dependency here
when it does not publish a formal EOL schedule or when its deprecation dates are redundant
(e.g. `dotnet-sdk` and `dotnet-aspnetcore` share the same schedule as `dotnet-runtime`).

```yaml
skip_deprecation_check:
  - bundler       # doesn't publish EOL schedule
  - dotnet-sdk    # same schedule as dotnet-runtime
  - nginx         # doesn't publish EOL schedule
```

---

## How to add a new stack (e.g. cflinuxfs6)

1. Add the stack to `build_stacks` in `config.yml`
2. The `build-binary` task is stack-agnostic — no new task directory is needed per stack.
   The pipeline passes the appropriate stack image via the `image:` key on the task step.
3. The Docker image resource and build jobs are generated automatically from `build_stacks` —
   no manual changes to `pipeline.yml` are needed
4. If a dependency is not yet validated on the new stack, add it to that dependency's
   `skip_lines` for the new stack until it is confirmed working

## How to add a new dependency

A dependency needs changes in two repos. For each version line, this pipeline generates:

1. **`source-<dep>-<line>`** resource: the depwatcher (`dockerfiles/depwatcher-go`) polls
   the upstream source, selected by `source_type` and `source_params` in `config.yml`, for
   new versions.
2. **`build-<dep>-<line>`** job: the `build-binary` task runs
   [`cloudfoundry/binary-builder`](https://github.com/cloudfoundry/binary-builder), which
   looks up a recipe by dependency name. The recipe downloads or compiles the artifact and
   the job uploads it to `buildpacks.cloudfoundry.org`, so buildpacks don't depend on
   upstream hosts at staging time and offline buildpacks can bundle it.
3. **`update-<dep>-<line>-<buildpack>`** job: opens a PR on the buildpack that adds the new
   version to `manifest.yml` and removes older ones according to `removal_strategy`.

Steps:

1. **binary-builder recipe** (merge first; without it the build job fails with
   `no recipe for "<name>"`). For an artifact that only needs downloading, such as a jar,
   add a `PassthroughRecipe` in `internal/recipe/passthrough.go` and add the name to the
   lists in `internal/recipe/recipe_test.go`. Example: cloudfoundry/binary-builder#123.
2. **Watcher** in this repo. Add an entry under `dependencies:` in `config.yml` with at minimum:
   - `buildpacks` with at least one buildpack and version line
   - `source_type` and `source_params` (e.g. `maven` with group/artifact id, or
     `github_releases` with `repo` and a `glob` that matches only the release asset)
   - `versions_to_keep`
   - `any_stack: true` if the binary is not OS-native, omit otherwise

   Add the dependency name to `skip_deprecation_check` if it has no formal EOL schedule.
   Examples: #683 (`github_releases`), #682 (`maven`).
3. Run `./bin/update-pipelines -p dependency-builds` to apply.
4. **Buildpack support**: the update job only edits the `dependencies:` list in
   `manifest.yml`. For a dependency the buildpack doesn't know yet, it still opens a PR that
   adds the entry, but nothing installs it: the buildpack also needs the name in
   `default_versions` / `url_to_dependency_map` and code that uses it. Merging only the
   pipeline PR is harmless at staging time, but the artifact would be bundled into offline
   buildpacks without being used. Either land buildpack support first, or keep the pipeline
   PR open and merge it together with the support PR. If the support PR adds its own manifest
   entry pointing at an upstream URL, drop that entry in favour of the pipeline's
   `buildpacks.cloudfoundry.org` one.

### JRE dependencies

`openjdk` (Liberica), `zulu` and `sapmachine` use JRE (JEP 322) version ordering, so
monthly patch releases (`21.0.12.1+1`) and rebuilds (`21.0.12+11`) replace the
current version in the buildpack manifest. To add another JRE, add its dependency
name to `JRE_DEPENDENCY_NAMES` in `tasks/update-buildpack-dependency/dependencies.rb`
and its source to the depwatcher JRE ordering (see
`dockerfiles/depwatcher-go/README.md`, "Java Dependencies Configuration").

## How to retire a version line

Remove the `line` entry from the relevant buildpack under `dependencies` in `config.yml` and
run `./bin/update-pipelines -p dependency-builds`. The build and update jobs for that line
will disappear from the pipeline. The versions already in the buildpack manifests are not
automatically removed — that requires a separate manifest cleanup PR.
