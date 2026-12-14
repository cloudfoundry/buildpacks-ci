require 'spec_helper'
require 'date'

require_relative '../../../tasks/bump-buildpack-version/bump_version'

RSpec.describe BumpBuildpackVersion::BumpVersion do
  TODAY = Date.new(2026, 12, 9)

  def config_for(language, dependencies, flags = {})
    {
      'dependencies' => dependencies.each_with_object({}) do |(name, lines), result|
        buildpack = { 'lines' => lines }
        buildpack['major_version_lines'] = true if flags[name]
        result[name] = { 'buildpacks' => { language => buildpack } }
      end
    }
  end

  def dep(name, version, stacks: ['cflinuxfs4'])
    {
      'name' => name,
      'version' => version,
      'cf_stacks' => stacks
    }
  end

  def manifest(*deps, defaults: nil, deprecations: nil)
    result = { 'dependencies' => deps }
    result['default_versions'] = default_versions(defaults) if defaults
    result['dependency_deprecation_dates'] = deprecation_dates(deprecations) if deprecations
    result
  end

  def default_versions(entries)
    entries.map { |name, version| { 'name' => name, 'version' => version } }
  end

  def deprecation_dates(entries)
    entries.map do |name, line, date|
      { 'name' => name, 'version_line' => line, 'date' => date }
    end
  end

  describe 'minor version lines (e.g. Python, Node, Ruby)' do
    subject(:policy) do
      described_class.new(
        config: config_for('python', 'python' => [{ 'line' => '3.11.X' }, { 'line' => '3.12.X' }]),
        language: 'python',
        today: TODAY
      )
    end

    it 'does not bump for a patch update within the same line' do
      old = manifest(dep('python', '3.11.9'))
      new = manifest(dep('python', '3.11.10'))

      expect(policy.required_bump(old, new)).to be_nil
    end

    it 'bumps minor when a new line is added' do
      old = manifest(dep('python', '3.11.9'))
      new = manifest(dep('python', '3.11.9'), dep('python', '3.12.4'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'bumps minor when an existing line is removed' do
      old = manifest(dep('python', '3.10.15'), dep('python', '3.11.9'))
      new = manifest(dep('python', '3.11.9'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'bumps minor when a minor line is removed, even if it is not pending EOL' do
      old = manifest(
        dep('python', '3.10.15'),
        deprecations: [['python', '3.10.x', Date.new(2030, 1, 1)]]
      )
      new = manifest(dep('python', '3.11.9'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'ignores duplicate entries for the same version on different stacks' do
      old = manifest(dep('python', '3.11.9', stacks: %w[cflinuxfs4 cflinuxfs5]))
      new = manifest(dep('python', '3.11.10', stacks: %w[cflinuxfs4 cflinuxfs5]))

      expect(policy.required_bump(old, new)).to be_nil
    end
  end

  describe 'major version lines (e.g. Java openjdk)' do
    subject(:policy) do
      described_class.new(
        config: config_for('java', 'openjdk' => [
                             { 'line' => '17.X.X' },
                             { 'line' => '21.X.X' },
                             { 'line' => '25.X.X' }
                           ]),
        language: 'java',
        today: TODAY
      )
    end

    it 'bumps minor when a new major line is added' do
      old = manifest(dep('openjdk', '17.0.12'), dep('openjdk', '21.0.5'))
      new = manifest(dep('openjdk', '17.0.12'), dep('openjdk', '21.0.5'), dep('openjdk', '25.0.1'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'bumps minor when an end-of-life major line is removed' do
      old = manifest(
        dep('openjdk', '8.0.1'),
        dep('openjdk', '17.0.12'),
        deprecations: [['openjdk', '8.x', Date.new(2025, 1, 1)]]
      )
      new = manifest(dep('openjdk', '17.0.12'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'bumps major when a major line that is not end-of-life is removed' do
      old = manifest(
        dep('openjdk', '17.0.12'),
        dep('openjdk', '21.0.5'),
        deprecations: [['openjdk', '17.x', Date.new(2030, 1, 1)]]
      )
      new = manifest(dep('openjdk', '21.0.5'))

      expect(policy.required_bump(old, new)).to eq(:major)
    end

    it 'bumps major when a removed major line has no deprecation date' do
      old = manifest(dep('openjdk', '17.0.12'), dep('openjdk', '21.0.5'))
      new = manifest(dep('openjdk', '21.0.5'))

      expect(policy.required_bump(old, new)).to eq(:major)
    end

    it 'treats the deprecation date as end-of-life on that day' do
      old = manifest(
        dep('openjdk', '17.0.12'),
        dep('openjdk', '21.0.5'),
        deprecations: [['openjdk', '17.x', TODAY]]
      )
      new = manifest(dep('openjdk', '21.0.5'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'falls back to the config deprecation date when the manifest has none' do
      policy = described_class.new(
        config: config_for('java', 'openjdk' => [
                             { 'line' => '17.X.X', 'deprecation_date' => '2025-01-01' },
                             { 'line' => '21.X.X' }
                           ]),
        language: 'java',
        today: TODAY
      )
      old = manifest(dep('openjdk', '17.0.12'), dep('openjdk', '21.0.5'))
      new = manifest(dep('openjdk', '21.0.5'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'does not bump for a patch update within a major line' do
      old = manifest(dep('openjdk', '21.0.5'))
      new = manifest(dep('openjdk', '21.0.6'))

      expect(policy.required_bump(old, new)).to be_nil
    end
  end

  describe 'removing the last line of a raw major version' do
    it 'bumps major for Ruby 4.0 when only 3.x remains' do
      policy = described_class.new(
        config: config_for('ruby', 'ruby' => [
                             { 'line' => '3.3.X' }, { 'line' => '3.4.X' }, { 'line' => '4.0.X' }
                           ]),
        language: 'ruby',
        today: TODAY
      )
      old = manifest(dep('ruby', '3.4.1'), dep('ruby', '4.0.0'))
      new = manifest(dep('ruby', '3.4.1'))

      expect(policy.required_bump(old, new)).to eq(:major)
    end

    it 'bumps minor when another Ruby 3.x line remains' do
      policy = described_class.new(
        config: config_for('ruby', 'ruby' => [{ 'line' => '3.3.X' }, { 'line' => '3.4.X' }]),
        language: 'ruby',
        today: TODAY
      )
      old = manifest(dep('ruby', '3.3.1'), dep('ruby', '3.4.1'))
      new = manifest(dep('ruby', '3.4.1'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'bumps major for dotnet 8.0 when 10.0 remains' do
      policy = described_class.new(
        config: config_for('dotnet-core', 'dotnet-runtime' => [
                             { 'line' => '8.0.X' }, { 'line' => '9.0.X' }, { 'line' => '10.0.X' }
                           ]),
        language: 'dotnet-core',
        today: TODAY
      )
      old = manifest(dep('dotnet-runtime', '8.0.1'), dep('dotnet-runtime', '10.0.1'))
      new = manifest(dep('dotnet-runtime', '10.0.1'))

      expect(policy.required_bump(old, new)).to eq(:major)
    end

    it 'bumps minor for jruby 10.0 when 10.1 remains' do
      policy = described_class.new(
        config: config_for('ruby', 'jruby' => [{ 'line' => '9.4.X' }, { 'line' => '10.0.X' }, { 'line' => '10.1.X' }]),
        language: 'ruby',
        today: TODAY
      )
      old = manifest(dep('jruby', '10.0.1'), dep('jruby', '10.1.1'))
      new = manifest(dep('jruby', '10.1.1'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'bumps minor when the last raw major line is removed but is end-of-life' do
      policy = described_class.new(
        config: config_for('ruby', 'ruby' => [{ 'line' => '3.4.X' }, { 'line' => '4.0.X' }]),
        language: 'ruby',
        today: TODAY
      )
      old = manifest(
        dep('ruby', '3.4.1'),
        dep('ruby', '4.0.0'),
        deprecations: [['ruby', '4.0.x', Date.new(2025, 1, 1)]]
      )
      new = manifest(dep('ruby', '3.4.1'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end
  end

  describe 'Go 1.NN lines' do
    subject(:policy) do
      described_class.new(
        config: config_for(
          'go',
          {
            'go' => [
              { 'line' => '1.25.X', 'deprecation_date' => '2026-08-19' },
              { 'line' => '1.26.X' },
              { 'line' => '1.27.X' }
            ]
          },
          { 'go' => true }
        ),
        language: 'go',
        today: TODAY
      )
    end

    it 'bumps minor when a new Go line is added' do
      old = manifest(dep('go', '1.25.3'), dep('go', '1.26.0'))
      new = manifest(dep('go', '1.25.3'), dep('go', '1.26.0'), dep('go', '1.27.0'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'bumps minor when an end-of-life Go line is removed' do
      old = manifest(dep('go', '1.25.3'), dep('go', '1.26.0'))
      new = manifest(dep('go', '1.26.0'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'bumps major when a Go line that is not end-of-life is removed' do
      old = manifest(dep('go', '1.26.3'), dep('go', '1.27.0'))
      new = manifest(dep('go', '1.27.0'))

      expect(policy.required_bump(old, new)).to eq(:major)
    end

    it 'keeps the 1.NN line key in the change description' do
      old = manifest(dep('go', '1.25.3'))
      new = manifest(dep('go', '1.25.3'), dep('go', '1.26.0'))

      expect(policy.line_changes(old, new).map(&:to_s)).to contain_exactly(
        'go 1.26 (added, minor)'
      )
    end

    it 'bumps major when the default moves to a new Go line' do
      old = manifest(dep('go', '1.25.3'), dep('go', '1.26.0'), defaults: [['go', '1.25.x']])
      new = manifest(dep('go', '1.25.3'), dep('go', '1.26.0'), defaults: [['go', '1.26.x']])

      expect(policy.required_bump(old, new)).to eq(:major)
    end

    it 'bumps patch when the default moves within the same Go line' do
      old = manifest(dep('go', '1.25.3'), dep('go', '1.26.0'), defaults: [['go', '1.26.0']])
      new = manifest(dep('go', '1.25.3'), dep('go', '1.26.0'), defaults: [['go', '1.26.1']])

      expect(policy.required_bump(old, new)).to eq(:patch)
    end
  end

  describe 'default version changes' do
    subject(:policy) do
      described_class.new(
        config: config_for('python', 'python' => [{ 'line' => '3.10.X' }, { 'line' => '3.11.X' }]),
        language: 'python',
        today: TODAY
      )
    end

    it 'bumps patch for a patch-level default change' do
      old = manifest(dep('python', '3.10.1'), defaults: [['python', '3.10.1']])
      new = manifest(dep('python', '3.10.1'), defaults: [['python', '3.10.2']])

      expect(policy.required_bump(old, new)).to eq(:patch)
    end

    it 'bumps minor for a minor-level default change' do
      old = manifest(dep('python', '3.10.1'), dep('python', '3.11.0'), defaults: [['python', '3.10.x']])
      new = manifest(dep('python', '3.10.1'), dep('python', '3.11.0'), defaults: [['python', '3.11.x']])

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'bumps major for a major-level default change' do
      policy = described_class.new(
        config: config_for('java', 'openjdk' => [{ 'line' => '17.X.X' }, { 'line' => '21.X.X' }]),
        language: 'java',
        today: TODAY
      )
      old = manifest(dep('openjdk', '17.0.1'), dep('openjdk', '21.0.1'), defaults: [['openjdk', '17.x']])
      new = manifest(dep('openjdk', '17.0.1'), dep('openjdk', '21.0.1'), defaults: [['openjdk', '21.x']])

      expect(policy.required_bump(old, new)).to eq(:major)
    end

    it 'ignores defaults for dependencies without a declared line' do
      old = manifest(
        dep('httpd', '2.4.71'),
        defaults: [['httpd', '2.4.71']]
      )
      new = manifest(
        dep('httpd', '3.0.0'),
        defaults: [['httpd', '3.0.0']]
      )

      expect(policy.required_bump(old, new)).to be_nil
    end

    it 'supports the hash form of default_versions' do
      old = manifest(dep('python', '3.10.1'), dep('python', '3.11.0'))
      old['default_versions'] = { 'python' => '3.10.x' }
      new = manifest(dep('python', '3.10.1'), dep('python', '3.11.0'))
      new['default_versions'] = { 'python' => '3.11.x' }

      expect(policy.required_bump(old, new)).to eq(:minor)
    end
  end

  describe 'mixed changes' do
    subject(:policy) do
      described_class.new(
        config: config_for(
          'go',
          {
            'go' => [{ 'line' => '1.25.X' }, { 'line' => '1.26.X' }],
            'openjdk' => [{ 'line' => '17.X.X' }, { 'line' => '21.X.X' }]
          },
          { 'go' => true }
        ),
        language: 'go',
        today: TODAY
      )
    end

    it 'takes the most significant bump' do
      old = manifest(
        dep('go', '1.25.3'),
        dep('openjdk', '17.0.12'),
        dep('openjdk', '21.0.5'),
        defaults: [['openjdk', '17.x']]
      )
      new = manifest(
        dep('go', '1.26.0'),
        dep('openjdk', '21.0.5'),
        defaults: [['openjdk', '21.x']]
      )

      expect(policy.required_bump(old, new)).to eq(:major)
    end
  end

  describe 'versions without a line concept' do
    subject(:policy) do
      described_class.new(
        config: config_for('python', 'pip' => [{ 'line' => 'latest' }], 'python' => [{ 'line' => '3.12.X' }]),
        language: 'python',
        today: TODAY
      )
    end

    it 'ignores latest dependencies' do
      old = manifest(dep('pip', '24.0'))
      new = manifest(dep('pip', '25.0'))

      expect(policy.required_bump(old, new)).to be_nil
    end

    it 'ignores dependencies that are not declared in the config' do
      old = manifest(dep('libbuildpack', '1.0.0'))
      new = manifest(dep('libbuildpack', '2.0.0'))

      expect(policy.required_bump(old, new)).to be_nil
    end

    it 'ignores date-based versions' do
      old = manifest(dep('python', '20240101_RC1'))
      new = manifest(dep('python', '20240101_RC2'))

      expect(policy.required_bump(old, new)).to be_nil
    end
  end

  describe 'nginx' do
    subject(:policy) do
      described_class.new(
        config: config_for('nginx', 'nginx' => [{ 'line' => '1.30.X' }, { 'line' => '1.31.X' }]),
        language: 'nginx',
        today: TODAY
      )
    end

    it 'treats a stable/mainline parity change as a minor line change' do
      old = manifest(dep('nginx', '1.30.0'))
      new = manifest(dep('nginx', '1.31.0'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end

    it 'keeps the same parity in the same line' do
      old = manifest(dep('nginx', '1.30.0'))
      new = manifest(dep('nginx', '1.32.0'))

      expect(policy.required_bump(old, new)).to be_nil
    end

    it 'bumps minor when a parity line is removed' do
      old = manifest(dep('nginx', '1.30.0'), dep('nginx', '1.31.0'))
      new = manifest(dep('nginx', '1.31.0'))

      expect(policy.required_bump(old, new)).to eq(:minor)
    end
  end

  describe '#target_version' do
    subject(:policy) do
      described_class.new(
        config: config_for('python', 'python' => [{ 'line' => '3.11.X' }, { 'line' => '3.12.X' }]),
        language: 'python',
        today: TODAY
      )
    end

    let(:old_manifest) { manifest(dep('python', '3.11.9')) }
    let(:new_manifest) { manifest(dep('python', '3.11.9'), dep('python', '3.12.4')) }

    it 'bumps to the next minor over the last release' do
      expect(
        policy.target_version(
          current_version: '1.10.45',
          last_release_version: '1.10.44',
          old_manifest: old_manifest,
          new_manifest: new_manifest
        )
      ).to eq('1.11.0')
    end

    it 'leaves VERSION alone when it already satisfies the bump' do
      expect(
        policy.target_version(
          current_version: '1.11.0',
          last_release_version: '1.10.44',
          old_manifest: old_manifest,
          new_manifest: new_manifest
        )
      ).to be_nil
    end

    it 'leaves a higher manual version alone' do
      expect(
        policy.target_version(
          current_version: '2.0.0',
          last_release_version: '1.10.44',
          old_manifest: old_manifest,
          new_manifest: new_manifest
        )
      ).to be_nil
    end

    it 'returns nil when no line changed' do
      expect(
        policy.target_version(
          current_version: '1.10.45',
          last_release_version: '1.10.44',
          old_manifest: old_manifest,
          new_manifest: old_manifest
        )
      ).to be_nil
    end

    it 'bumps to the next major over the last release' do
      major_old = manifest(dep('python', '3.10.1'), dep('python', '3.11.0'), defaults: [['python', '3.10.x']])
      major_new = manifest(dep('python', '3.10.1'), dep('python', '3.11.0'), defaults: [['python', '4.0.x']])

      expect(
        policy.target_version(
          current_version: '1.10.45',
          last_release_version: '1.10.44',
          old_manifest: major_old,
          new_manifest: major_new
        )
      ).to eq('2.0.0')
    end

    it 'bumps to the next patch over the last release' do
      patch_old = manifest(dep('python', '3.11.1'), defaults: [['python', '3.11.1']])
      patch_new = manifest(dep('python', '3.11.1'), defaults: [['python', '3.11.2']])

      expect(
        policy.target_version(
          current_version: '1.10.44',
          last_release_version: '1.10.44',
          old_manifest: patch_old,
          new_manifest: patch_new
        )
      ).to eq('1.10.45')
    end
  end

  describe '#target_version with a major line removal' do
    subject(:policy) do
      described_class.new(
        config: config_for('java', 'openjdk' => [{ 'line' => '17.X.X' }, { 'line' => '21.X.X' }]),
        language: 'java',
        today: TODAY
      )
    end

    it 'bumps major when a non-EOL major line is removed' do
      expect(
        policy.target_version(
          current_version: '5.1.5',
          last_release_version: '5.1.4',
          old_manifest: manifest(
            dep('openjdk', '17.0.12'),
            dep('openjdk', '21.0.5'),
            deprecations: [['openjdk', '17.x', Date.new(2030, 1, 1)]]
          ),
          new_manifest: manifest(dep('openjdk', '21.0.5'))
        )
      ).to eq('6.0.0')
    end
  end

  describe 'two-part dependency versions' do
    subject(:policy) do
      described_class.new(
        config: config_for('java', 'mariadb-jdbc' => [{ 'line' => '3.X.X' }]),
        language: 'java',
        today: TODAY
      )
    end

    it 'parses and compares them' do
      old = manifest(dep('mariadb-jdbc', '3.4'))
      new = manifest(dep('mariadb-jdbc', '3.5'))

      expect(policy.required_bump(old, new)).to be_nil
    end
  end

  describe '#changes descriptions' do
    subject(:policy) do
      described_class.new(
        config: config_for('python', 'python' => [{ 'line' => '3.11.X' }, { 'line' => '3.12.X' }]),
        language: 'python',
        today: TODAY
      )
    end

    it 'describes added and removed lines with their severity' do
      old = manifest(dep('python', '3.11.9'))
      new = manifest(dep('python', '3.12.4'))

      expect(policy.changes(old, new).map(&:to_s)).to contain_exactly(
        'python 3.11 (removed, minor)',
        'python 3.12 (added, minor)'
      )
    end

    it 'describes a default change' do
      old = manifest(dep('python', '3.11.9'), dep('python', '3.12.0'), defaults: [['python', '3.11.x']])
      new = manifest(dep('python', '3.11.9'), dep('python', '3.12.0'), defaults: [['python', '3.12.x']])

      expect(policy.changes(old, new).map(&:to_s)).to contain_exactly(
        'python 3.11.x -> 3.12.x (default changed, minor)'
      )
    end
  end
end
