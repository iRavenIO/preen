#!/bin/sh
# Checks the workflows in .github for the rules that keep a release and its secrets safe. It reads
# the YAML with the Ruby that comes with macOS.
# Usage: ci-workflows-test.sh [folder with ci.yml and release.yml]
set -eu
here=$(cd "$(dirname "$0")" && pwd)
exec /usr/bin/ruby -ryaml - "${1:-$here/../../.github/workflows}" <<'RUBY'
dir = ARGV[0]
$failed = false
def bad(text)
  puts "FAIL #{text}"
  $failed = true
end

files = Dir[File.join(dir, '*.yml')].sort
bad 'ci.yml and release.yml are not both there' unless (%w[ci.yml release.yml] - files.map { |f| File.basename(f) }).empty?

files.each do |file|
  name = File.basename(file)
  text = File.read(file)
  flow = YAML.safe_load(text, aliases: false)
  # YAML 1.1 reads the key "on" as true.
  on = flow['on'] || flow[true]
  bad "#{name}: pull_request_target" if text.include?('pull_request_target')
  bad "#{name}: workflow_run" if on.is_a?(Hash) && on.key?('workflow_run')
  bad "#{name}: the permissions at the top must be contents: read" unless flow['permissions'] == { 'contents' => 'read' }
  bad "#{name}: secrets are passed on" if text.match?(/secrets:\s*inherit/)
  bad "#{name}: a secret outside release.yml" if name != 'release.yml' && text.include?('secrets.')

  flow['jobs'].each do |id, job|
    at = "#{name}: #{id}"
    if job['permissions'] && job['permissions'] != { 'contents' => 'read' }
      allowed = { 'publish' => { 'contents' => 'write' },
                  'attest' => { 'contents' => 'read', 'id-token' => 'write', 'attestations' => 'write' } }
      bad "#{at}: may write" unless name == 'release.yml' && job['permissions'] == allowed[id]
    end
    bad "#{at}: may ask for an identity token" if job['permissions'].to_h.key?('id-token') && !(name == 'release.yml' && id == 'attest')
    next if job['uses'] == './.github/workflows/ci.yml' && !job.key?('secrets')
    bad "#{at}: uses another workflow" if job['uses']
    bad "#{at}: no time limit" unless job['timeout-minutes']
    bad "#{at}: the image is not named" if job['runs-on'].to_s.include?('latest')
    bad "#{at}: a secret in the environment of the job" if job['env'].to_s.include?('secrets')
    (job['steps'] || []).each do |step|
      use = step['uses']
      bad "#{at}: #{use} is not pinned to a commit" if use && !use.match?(/@[0-9a-f]{40}\z/)
      bad "#{at}: an expression inside run" if step['run'].to_s.include?('${{')
      bad "#{at}: a secret given to an action" if step['with'].to_s.include?('secrets')
      if use.to_s.start_with?('actions/checkout@') && (step['with'] || {})['persist-credentials'] != false
        bad "#{at}: the checkout keeps its token"
      end
    end
    text.lines.grep(/uses: [^.\s]/).each do |line|
      bad "#{name}: a pinned action without its version: #{line.strip}" unless line.match?(/# v\d+\.\d+\.\d+/)
    end
  end

  next unless name == 'release.yml'
  jobs = flow['jobs']
  bad 'release: data- tags start it' unless on.dig('push', 'tags').to_a.include?('!data-**')
  bad 'release: starts on more than tags' unless on.keys == ['push'] && on['push'].keys == ['tags']
  bad 'release: tests do not call ci.yml' unless jobs.dig('test', 'uses') == './.github/workflows/ci.yml'
  bad 'release: signing does not wait for the tests' unless Array(jobs.dig('sign', 'needs')).include?('test')
  bad 'release: the attestation does not wait for signing' unless Array(jobs.dig('attest', 'needs')).include?('sign')
  bad 'release: publishing does not wait for the attestation' unless Array(jobs.dig('publish', 'needs')).include?('attest')
  steps = jobs.dig('attest', 'steps').to_a
  check = steps.index { |s| s['run'].to_s.include?('sha256sum --strict -c') }
  made = steps.index { |s| s['uses'].to_s.start_with?('actions/attest@') }
  bad 'release: the checksums are not checked before the attestation' unless check && made && check < made
  jobs.each do |id, job|
    bad "release: #{id} runs after a fault" if job['if']
    next if %w[gate sign].include?(id)
    bad "release: secrets in the job #{id}" if job.to_s.include?('secrets.')
  end
  # The gate learns only whether a secret is there.
  jobs.dig('gate', 'steps').to_a.each do |step|
    (step['env'] || {}).each_value do |v|
      bad 'release: the gate reads a secret value' if v.to_s.include?('secrets.') && !v.to_s.match?(/\A\$\{\{ secrets\.\w+ != '' \}\}\z/)
    end
  end
  first = jobs.dig('gate', 'steps', 0, 'env').to_h.keys
  wanted = %w[APPLE_APPLICATION_P12_BASE64 APPLE_APPLICATION_P12_PASSWORD APPLE_INSTALLER_P12_BASE64
              APPLE_INSTALLER_P12_PASSWORD APPLE_NOTARY_KEY_P8 APPLE_NOTARY_KEY_ID APPLE_NOTARY_ISSUER_ID APPLE_TEAM_ID]
  bad 'release: the first step does not check all eight secrets' unless first.sort == wanted.sort
  bad 'release: another secret is used' unless (text.scan(/secrets\.(\w+)/).flatten - wanted).empty?
  sign = jobs.dig('sign', 'steps').to_a
  remove = sign.find { |s| s['run'].to_s.include?('ci-sign.sh remove') }
  bad 'release: the keychain is not always removed' unless remove && remove['if'] == 'always()'
  bad 'release: a cache in the signing job' if sign.any? { |s| s['uses'].to_s.start_with?('actions/cache@') }
  bad 'release: the signing job has no whole history' unless sign.any? { |s| (s['with'] || {})['fetch-depth'] == 0 }
end

exit 1 if $failed
puts 'ci-workflows-test: ok'
RUBY
