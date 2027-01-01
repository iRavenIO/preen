#!/bin/sh
# Checks the workflows in .github for the rules that keep a release and its secrets safe. It reads
# the YAML with the Ruby that comes with macOS.
# Usage: ci-workflows-test.sh [folder with ci.yml, main.yml and release.yml]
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
bad 'ci.yml, main.yml and release.yml are not all there' unless (%w[ci.yml main.yml release.yml] - files.map { |f| File.basename(f) }).empty?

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
    # Reading is no danger: the job that asks GitHub for earlier rounds.
    asks = { 'actions' => 'read', 'contents' => 'read', 'pull-requests' => 'read' }
    if job['permissions'] && ![{ 'contents' => 'read' }, asks].include?(job['permissions'])
      allowed = { 'publish' => { 'contents' => 'write' },
                  'attest' => { 'contents' => 'read', 'id-token' => 'write', 'attestations' => 'write' } }
      bad "#{at}: may write" unless name == 'release.yml' && job['permissions'] == allowed[id]
    end
    bad "#{at}: may ask for an identity token" if job['permissions'].to_h.key?('id-token') && !(name == 'release.yml' && id == 'attest')
    if job['uses'] == './.github/workflows/ci.yml' && !job.key?('secrets')
      # Tests are left out only when ci-tested.sh says so.
      with = job['with'].to_h
      from = with['tested'].to_s[/\A\$\{\{ needs\.(\w+)\.outputs\.tested == 'true' \}\}\z/, 1]
      asked = from && flow['jobs'][from].to_h
      step = asked && (asked['steps'] || []).find { |s| s['id'] == 'ask' }
      bad "#{at}: another reason to leave out tests" unless with.empty? || with.keys == ['tested'] && step &&
        Array(job['needs']).include?(from) && asked['outputs'] == { 'tested' => '${{ steps.ask.outputs.tested }}' } &&
        step['run'] == 'app/Tools/ci-tested.sh "$GITHUB_SHA" >>"$GITHUB_OUTPUT"'
      bad "#{at}: the tests have a condition" if job['if']
      next
    end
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
      # The licence notices name the exact Go version, so it comes from one place.
      if use.to_s.start_with?('actions/setup-go@') && (step['with'] || {}).slice('go-version', 'go-version-file') != { 'go-version-file' => 'core/go.mod' }
        bad "#{at}: the Go version does not come from core/go.mod"
      end
    end
    text.lines.grep(/uses: [^.\s]/).each do |line|
      bad "#{name}: a pinned action without its version: #{line.strip}" unless line.match?(/# v\d+\.\d+\.\d+/)
    end
  end

  if name == 'ci.yml'
    bad 'ci: starts on something else' unless on.keys.sort == %w[pull_request workflow_call]
    input = on['workflow_call'].to_h
    bad 'ci: another input than tested' unless input.keys == ['inputs'] && input['inputs'].keys == ['tested'] &&
      input['inputs']['tested'].slice('type', 'default') == { 'type' => 'boolean', 'default' => false }
    macs, short = flow['jobs'].partition { |_, j| j['runs-on'].to_s.include?('macos') }
    bad 'ci: no short job that always runs' unless short.length == 1 && !short[0][1].key?('if') && !short[0][1].key?('needs')
    reports, tests = macs.partition { |_, j| j['continue-on-error'] }
    # GitHub takes a required job that was left out as passed. On a pull request the input is not there, and a job
    # that waits for another one could be left out.
    tests.each do |id, j|
      bad "ci: #{id} has another condition" unless j['if'] == '${{ !inputs.tested }}'
      bad "ci: #{id} waits for another job" if j.key?('needs')
    end
    reports.each { |id, j| bad "ci: #{id} runs again" unless j['if'].to_s.start_with?('${{ !inputs.tested && ') }
    names = tests.flat_map do |_, j|
      axes = j.dig('strategy', 'matrix').to_h.map { |k, v| v.map { |x| [k, x] } }
      sets = axes.empty? ? [[]] : axes[0].product(*axes[1..])
      sets.map { |set| set.reduce(j['name']) { |n, (k, v)| n.sub("${{ matrix.#{k} }}", v) } }
    end
    script = File.join(dir, '../../app/Tools/ci-tested.sh')
    if File.exist?(script)
      known = File.read(script)[/^required='(.*?)'$/m, 1].to_s.lines.map(&:chomp)
      bad 'ci: ci-tested.sh names other jobs' unless known.sort == names.sort && names.length == 13
    end
  end

  if name == 'main.yml'
    bad 'main: starts on something else' unless on == { 'push' => { 'branches' => ['main'] } }
    bad 'main: does not call ci.yml' unless flow['jobs'].dig('test', 'uses') == './.github/workflows/ci.yml'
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

go_mod = File.join(dir, '../../core/go.mod')
bad 'core/go.mod names no exact Go version' if File.exist?(go_mod) && !File.read(go_mod).match?(/^toolchain go\d+\.\d+\.\d+$/)

exit 1 if $failed
puts 'ci-workflows-test: ok'
RUBY
