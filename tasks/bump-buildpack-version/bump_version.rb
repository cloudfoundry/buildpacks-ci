require 'date'
require 'semver'

module BumpBuildpackVersion
  # Decides how a buildpack manifest change should bump the buildpack version.
  #
  # The rules follow Paketo RFC 0029 ("Semantic Versioning of Buildpacks and
  # Builders"), with one Cloud Foundry-specific adaptation: Go declares its
  # 1.NN releases as version lines, but each 1.NN behaves like a major release.
  # Those lines are flagged with `major_version_lines: true` in
  # pipelines/dependency-builds/config.yml.
  #
  # Add/remove events are detected at version-line granularity, exactly as the
  # lines are declared in config.yml:
  #
  #   * ADD line (minor or major)                  => minor
  #   * REMOVE minor line                          => minor
  #   * REMOVE major line that is end-of-life      => minor
  #   * REMOVE major line that is not end-of-life  => major
  #   * CHANGE DEFAULT (patch/minor/major)         => patch/minor/major
  #
  # A removal is "major" when it drops the last declared line for that
  # dependency's major version (for example Ruby 4.0 while only 3.x remains).
  # Removing one minor line while another line of the same major remains is
  # minor. Go is flagged with `major_version_lines: true` because every Go
  # release shares major 1, so each 1.NN line is treated as its own major.
  #
  # Patch updates within a line are not line changes; ship-it keeps handling
  # those. `latest` / `node-lts` / date versions have no line concept and are
  # ignored.
  #
  # The most significant event wins: major > minor > patch.
  class BumpVersion
    DATE_VERSION_PATTERN = /\A\d{8}_RC\d+\z/
    SEVERITY_RANK = { patch: 1, minor: 2, major: 3 }.freeze

    Change = Struct.new(:name, :line, :action, :severity, :detail, keyword_init: true) do
      def to_s
        suffix = [severity, detail].compact.join(', ')
        "#{name} #{line} (#{action}, #{suffix})"
      end
    end

    def initialize(config:, language:, today: nil)
      @config = config || {}
      @language = language.to_s
      @today = today || Date.today
    end

    # Returns a Set of [dependency_name, line_key] for every manifest version
    # that belongs to a declared dependency version line.
    def line_set(manifest)
      dependencies(manifest).each_with_object(Set.new) do |dep, set|
        name = dep['name'].to_s
        granularity = line_granularity(name)
        next if granularity.nil?

        key = line_key(dep['version'], granularity)
        set << [name, key] unless key.nil?
      end
    end

    # Returns the line add/remove changes between two manifests.
    def line_changes(old_manifest, new_manifest)
      old_set = line_set(old_manifest)
      new_set = line_set(new_manifest)

      added_changes(new_set - old_set) + removed_changes(old_set - new_set, new_set, old_manifest)
    end

    # Returns default-version changes for dependencies that have declared
    # numeric version lines.
    def default_changes(old_manifest, new_manifest)
      old_defaults = default_versions(old_manifest)
      new_defaults = default_versions(new_manifest)

      (old_defaults.keys & new_defaults.keys).filter_map do |name|
        default_change(name, old_defaults[name], new_defaults[name])
      end
    end

    # Returns every add/remove/default change between two manifests, sorted for
    # stable commit messages.
    def changes(old_manifest, new_manifest)
      (line_changes(old_manifest, new_manifest) + default_changes(old_manifest, new_manifest))
        .sort_by { |change| [change.name, change.line, change.action] }
    end

    # Returns the most significant required bump (:patch, :minor, :major), or
    # nil when nothing needs a bump.
    def required_bump(old_manifest, new_manifest)
      changes(old_manifest, new_manifest)
        .map(&:severity)
        .max_by { |severity| SEVERITY_RANK.fetch(severity) }
    end

    # Returns the version string to write, or nil when no bump is required.
    #
    # The target is "at least" the required bump over the last released
    # version. If VERSION is already at or above that target (for example a
    # manual bump or an earlier automatic bump), this leaves it alone.
    def target_version(current_version:, last_release_version:, old_manifest:, new_manifest:)
      required = required_bump(old_manifest, new_manifest)
      return nil if required.nil?

      target = bump_version(last_release_version, required)
      return nil if target.nil?

      current = parse_version(current_version)
      return nil if current && current >= target

      "#{target.major}.#{target.minor}.#{target.patch}"
    end

    private

    def added_change(name, key)
      # Adding a minor or a major line is always a minor buildpack bump.
      Change.new(name: name, line: key, action: 'added', severity: :minor)
    end

    def added_changes(lines)
      lines.map { |name, key| added_change(name, key) }
    end

    def removed_changes(lines, new_set, old_manifest)
      lines.map do |name, key|
        remaining = new_set.select { |other_name, _| other_name == name }.map(&:last)
        removed_change(name, key, remaining, old_manifest)
      end
    end

    def default_change(name, old_version, new_version)
      return nil if line_granularity(name).nil?
      return nil if old_version.to_s == new_version.to_s

      severity = default_change_severity(name, old_version, new_version)
      return nil if severity.nil?

      Change.new(
        name: name,
        line: "#{old_version} -> #{new_version}",
        action: 'default changed',
        severity: severity
      )
    end

    def removed_change(name, key, remaining_keys, old_manifest)
      return Change.new(name: name, line: key, action: 'removed', severity: :minor) unless major_removal?(name, key, remaining_keys)

      if end_of_life?(name, key, old_manifest)
        Change.new(name: name, line: key, action: 'removed', severity: :minor, detail: 'end-of-life')
      else
        Change.new(name: name, line: key, action: 'removed', severity: :major, detail: 'not end-of-life')
      end
    end

    # A removal is a major removal when it drops the last declared line for
    # that dependency's major version. Removing Ruby 4.0 while 3.4 remains is
    # major; removing Ruby 3.3 while 3.4 remains is minor.
    #
    # Go needs `major_version_lines: true` because every Go release shares
    # major 1, so the raw major is useless for this decision.
    def major_removal?(name, key, remaining_keys)
      granularity = line_granularity(name)
      return false if granularity == :nginx
      return true if major_version_lines?(name) || granularity == :major

      removed_major = key.to_s.split('.').first
      remaining_keys.none? { |remaining| remaining.to_s.split('.').first == removed_major }
    end

    def default_change_severity(name, old_version, new_version)
      old_parsed = parse_default(old_version)
      new_parsed = parse_default(new_version)
      return nil if old_parsed.nil? || new_parsed.nil?
      return :major if crossed_major_line?(name, old_version, new_version)

      compare_versions(old_parsed, new_parsed)
    end

    # For dependencies whose declared lines are major releases (Go's 1.NN,
    # Java's 17, Node's 22, ...), crossing a line is a major change even when
    # the raw semver only moved the minor component.
    def crossed_major_line?(name, old_version, new_version)
      return false unless major_line?(name)

      normalized_line_key(old_version, name) != normalized_line_key(new_version, name)
    end

    def compare_versions(old_parsed, new_parsed)
      return :major if old_parsed.major != new_parsed.major
      return :minor if old_parsed.minor != new_parsed.minor
      return :patch if old_parsed.patch != new_parsed.patch

      nil
    end

    def bump_version(version, severity)
      parsed = parse_version(version)
      return nil if parsed.nil?

      case severity
      when :major then SemVer.new(parsed.major + 1, 0, 0)
      when :minor then SemVer.new(parsed.major, parsed.minor + 1, 0)
      when :patch then SemVer.new(parsed.major, parsed.minor, parsed.patch + 1)
      end
    end

    def dependencies(manifest)
      return [] unless manifest.is_a?(Hash)

      manifest['dependencies'] || []
    end

    def default_versions(manifest)
      defaults = manifest.is_a?(Hash) ? manifest['default_versions'] : nil

      case defaults
      when Array
        defaults.grep(Hash).to_h { |entry| [entry['name'].to_s, entry['version']] }
      when Hash
        defaults.transform_keys(&:to_s)
      else
        {}
      end
    end

    def major_line?(name)
      return false if @language == 'nginx' && name == 'nginx'
      return true if major_version_lines?(name)

      line_granularity(name) == :major
    end

    def major_version_lines?(name)
      buildpack = buildpack_config(name)
      !!(buildpack && buildpack['major_version_lines'])
    end

    def end_of_life?(name, key, old_manifest)
      date = manifest_deprecation_date(name, key, old_manifest) ||
             configured_deprecation_date(name, key)
      return false if date.nil?

      date <= @today
    end

    def manifest_deprecation_date(name, key, manifest)
      return nil unless manifest.is_a?(Hash)

      entries = manifest['dependency_deprecation_dates']
      return nil unless entries.is_a?(Array)

      entry = entries.find do |candidate|
        candidate.is_a?(Hash) &&
          candidate['name'].to_s == name &&
          normalized_line_key(candidate['version_line'], name) == key
      end

      entry && parse_date(entry['date'])
    end

    def configured_deprecation_date(name, key)
      entry = configured_lines(name).find do |line|
        line.is_a?(Hash) && normalized_line_key(line['line'], name) == key
      end

      entry && parse_date(entry['deprecation_date'])
    end

    def parse_date(value)
      return value if value.is_a?(Date)
      return value.to_date if value.is_a?(Time)

      text = value.to_s.strip
      return nil if text.empty?

      Date.parse(text)
    rescue ArgumentError
      nil
    end

    def line_granularity(name)
      return :nginx if @language == 'nginx' && name == 'nginx'

      line = first_configured_line(name)
      line.nil? ? nil : granularity_from_line(line)
    end

    def buildpack_config(name)
      @config.dig('dependencies', name, 'buildpacks', @language)
    end

    def configured_lines(name)
      buildpack = buildpack_config(name)
      return [] if buildpack.nil?

      lines = buildpack['lines'] || @config.dig('dependencies', name, 'lines') || []
      lines || []
    end

    def first_configured_line(name)
      line = configured_lines(name).first
      return nil if line.nil?

      line.is_a?(Hash) ? line['line'].to_s : line.to_s
    end

    def granularity_from_line(line)
      x_index = line.downcase.index('x')
      return nil if x_index.nil?

      case line[0...x_index].count('.')
      when 1 then :major
      when 2 then :minor
      end
    end

    def line_key(version, granularity)
      return nil if ignored_version?(version)

      parsed = parse_version(version)
      return nil if parsed.nil?

      key_for(parsed, granularity)
    end

    def normalized_line_key(line, name)
      granularity = line_granularity(name)
      return nil if granularity.nil?

      parsed = parse_default(line)
      return nil if parsed.nil?

      key_for(parsed, granularity)
    end

    def key_for(parsed, granularity)
      case granularity
      when :major then parsed.major.to_s
      when :minor then "#{parsed.major}.#{parsed.minor}"
      when :nginx then "#{parsed.major}.#{parsed.minor.even? ? 'stable' : 'mainline'}"
      end
    end

    def ignored_version?(version)
      version.nil? || DATE_VERSION_PATTERN.match?(version.to_s)
    end

    # Dependency manifests use line placeholders such as "3.12.x", "17.x" and
    # "1.25.X" for default and deprecation versions. Replace the placeholder
    # with zero so it can be compared as semver.
    def parse_default(version)
      raw = version.to_s.sub(/\Av/, '').gsub(/[xX]/, '0')
      return nil if raw.empty?

      parse_version(raw)
    end

    def parse_version(version)
      raw = version.to_s.sub(/\Av/, '')
      return nil if raw.empty?

      # Two-part versions such as "11.0" are common in manifests and are not
      # valid SemVer until padded.
      SemVer.parse(raw) || SemVer.parse("#{raw}.0")
    end
  end
end
