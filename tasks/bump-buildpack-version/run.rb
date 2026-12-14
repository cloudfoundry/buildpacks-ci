#!/usr/bin/env ruby
# frozen_string_literal: true

require 'date'
require 'fileutils'
require 'open3'
require 'tempfile'
require 'yaml'

require_relative '../../lib/commit'
require_relative 'bump_version'

BUILDPACK_DIR = 'buildpack'
BUILDPACKS_CI_DIR = 'buildpacks-ci'
SEMVER_TAG = /\Av\d+\.\d+\.\d+\z/.freeze

# All git and manifest operations run after Dir.chdir(BUILDPACK_DIR), so paths
# here are relative to the buildpack checkout.
def run!(*command)
  output, status = Open3.capture2e(*command)
  raise "command failed: #{command.join(' ')}\n#{output}" unless status.success?

  output
end

def git(*args)
  run!('git', *args).strip
end

def last_release_tag
  git('tag', '--list', 'v*', '--sort=-v:refname')
    .split("\n")
    .find { |tag| SEMVER_TAG.match?(tag) }
end

def manifest_at(ref)
  YAML.safe_load(git('show', "#{ref}:manifest.yml"), permitted_classes: [Date, Time], aliases: true)
end

def current_manifest
  YAML.safe_load_file('manifest.yml', permitted_classes: [Date, Time], aliases: true)
end

def current_version
  File.read('VERSION').strip
end

def configure_git!
  email = ENV.fetch('GIT_USER_EMAIL', 'app-runtime-interfaces@cloudfoundry.org')
  name = ENV.fetch('GIT_USER_NAME', 'ARI WG Git Bot')

  git('config', 'user.email', email)
  git('config', 'user.name', name)
end

def commit_message(version, changes)
  lines = ["Bump version to #{version}", '']
  lines << 'Dependency changes since the last release:'
  changes.each { |change| lines << "- #{change}" }
  lines.join("\n")
end

def write_heading(temp, new_version)
  heading = "v#{new_version} #{Time.now.strftime('%b %d, %Y')}\n"
  temp.write heading
  temp.write '=' * heading.length
  temp.write "\n\n"
end

def write_recent_commits(temp, old_version)
  commits = begin
    Commit.recent(old_version)
  rescue StandardError
    nil
  end

  if commits
    commits.each do |commit|
      next if commit.subject.to_s.include?('[ci skip]')

      temp.write commit.to_s
      temp.write "\n\n"
    end
  else
    temp.write `git log v#{old_version}..HEAD`
    temp.write "\n"
  end
end

def append_existing_changelog(temp)
  return unless File.exist?('CHANGELOG')

  File.open('CHANGELOG', 'r') { |changelog| IO.copy_stream(changelog, temp) }
end

# Prepends a heading for the new version, followed by commits since the last
# release, to CHANGELOG. This mirrors scripts/bump and keeps the existing
# finalize-buildpack release-note extraction working.
def prepend_changelog(new_version, last_release)
  temp = Tempfile.new('CHANGELOG')

  write_heading(temp, new_version)
  write_recent_commits(temp, last_release.sub(/\Av/, ''))
  append_existing_changelog(temp)
  temp.close
  FileUtils.cp(temp.path, 'CHANGELOG')
ensure
  temp&.close unless temp&.closed?
  temp&.unlink
end

def log_changes(changes)
  changes.each { |change| puts "  - #{change}" }
end

def write_bump(version, target, bump, last_release, changes)
  puts "Bumping VERSION #{version} -> #{target} (#{bump})"
  log_changes(changes)

  File.write('VERSION', "#{target}\n")
  prepend_changelog(target, last_release)

  configure_git!
  git('add', 'VERSION', 'CHANGELOG')
  git('commit', '-m', commit_message(target, changes))
end

def bump_if_needed(policy)
  last_release = last_release_tag
  return puts('No semver release tag found; skipping version bump check.') if last_release.nil?

  old_manifest = manifest_at(last_release)
  new_manifest = current_manifest
  changes = policy.changes(old_manifest, new_manifest)
  return puts("No dependency changes since #{last_release}; no bump needed.") if changes.empty?

  version = current_version
  target = policy.target_version(
    current_version: version,
    last_release_version: last_release.sub(/\Av/, ''),
    old_manifest: old_manifest,
    new_manifest: new_manifest
  )

  if target.nil?
    puts "Dependency changes since #{last_release}, but VERSION #{version} already satisfies the required bump."
    return log_changes(changes)
  end

  write_bump(version, target, policy.required_bump(old_manifest, new_manifest), last_release, changes)
end

def main
  config = YAML.safe_load_file(
    File.join(BUILDPACKS_CI_DIR, 'pipelines/dependency-builds/config.yml'),
    permitted_classes: [Date, Time],
    aliases: true
  )

  policy = BumpBuildpackVersion::BumpVersion.new(
    config: config,
    language: ENV.fetch('LANGUAGE')
  )

  Dir.chdir(BUILDPACK_DIR) do
    bump_if_needed(policy)
  end
end

main if $PROGRAM_NAME == __FILE__
