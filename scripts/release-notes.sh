#!/usr/bin/env bash
# Release notes from the commits since the previous release. GitHub's
# "Generate release notes" lists merged pull requests only, and this
# repository commits to main directly, so it has nothing to list.
#
#     scripts/release-notes.sh [--claude] [--from REF] [--to REF] [--tag NAME]
#
# --claude  have Claude write the notes for users (needs ANTHROPIC_API_KEY,
#           curl and jq): sections New Features, Changes & Improvements, Bug
#           Fixes and Security, topics under them, one sentence per change,
#           internal work left out. Without a key, or when the call fails, it
#           says why on stderr and prints the grouped draft below instead.
# --from  the previous release; defaults to the latest tag before --to that
#         is not a prerelease (no hyphen, so v0.2.0 and not v0.3.0-rc.1),
#         the highest version when several tags share that commit
# --to    the end of the range; defaults to HEAD
# --tag   the name of the new release, for the compare link; defaults to
#         --to when that is a tag (no link for an untagged HEAD)
#
# Without --claude it prints a draft: one section per "Area: what changed"
# prefix of the commit subjects (compared case-insensitively; "Docs",
# "README" and "Plan" go together under Documentation), subjects without a
# short prefix under Other, merge commits left out. Either way it ends with
# a Full Changelog link when the tag is known. For example:
#
#     scripts/release-notes.sh --claude --tag v0.3.0 > /tmp/notes.md
#     gh release create v0.3.0 --notes-file /tmp/notes.md
set -euo pipefail

usage() { sed -n '2,27p' "$0" | sed 's/^# \{0,1\}//'; }

from="" to="HEAD" tag="" claude=""
while (($#)); do
	case $1 in
	--claude) claude=1; shift ;;
	--from) from=${2:?--from needs a ref}; shift 2 ;;
	--to) to=${2:?--to needs a ref}; shift 2 ;;
	--tag) tag=${2:?--tag needs a name}; shift 2 ;;
	-h | --help) usage; exit 0 ;;
	*) echo "release-notes.sh: unknown argument '$1'" >&2; usage >&2; exit 2 ;;
	esac
done

git rev-parse --verify --quiet "$to^{commit}" >/dev/null || {
	echo "release-notes.sh: '$to' is not a commit" >&2
	exit 1
}
if [[ -z $from ]]; then
	# The tag on $to itself does not count: start from its parent.
	base=$(git describe --tags --abbrev=0 --exclude '*-*' "$to^" 2>/dev/null) || {
		echo "release-notes.sh: no earlier release tag before '$to'; pass --from" >&2
		exit 1
	}
	# Several tags can share that commit (v0.1.0 and v0.2.0 do): take the
	# highest version.
	from=$(git tag --points-at "$base^{commit}" | grep -v -- - | sort -V | tail -n 1)
fi
git rev-parse --verify --quiet "$from^{commit}" >/dev/null || {
	echo "release-notes.sh: '$from' is not a commit" >&2
	exit 1
}
if [[ -z $tag ]] && git show-ref --verify --quiet "refs/tags/$to"; then
	tag=$to
fi

subjects=$(git log --reverse --no-merges --format='%s' "$from..$to")
if [[ -z $subjects ]]; then
	echo "release-notes.sh: no commits between '$from' and '$to'" >&2
	exit 1
fi

# The commits for Claude: subject and body, oldest first, merges left out.
commit_log() {
	git log --reverse --no-merges --format='--- %s%n%n%b' "$from..$to"
}

# What Claude is asked to do. The notes are for people who run Yomi, not
# for its developers.
read -r -d '' system_prompt <<'PROMPT' || true
You write the release notes of Yomi, a self-hosted media server (movies and
series) with an admin screen, a web app, a TV app and a phone app. You get
the commit messages since the previous release, oldest first. Write the
notes for the people who run and use Yomi, not for its developers.

Format (GitHub Markdown, English):

## New Features
### <topic>
- <one change>

## Changes & Improvements
### <topic>
- <one change>

## Bug Fixes
### <topic>
- Fixed <what went wrong>.

## Security
- <one change>

Rules:
- Only sections that have something; no emoji; no intro, no summary, no
  closing line, no Full Changelog link (it is added after your text).
- Topics are what a user knows: Subtitles, Web app, Admin screen, TV
  pairing, Playback, Library scan, Installation, and so on. Use as few
  topics as you can; one with a single bullet is fine. Leave the topic
  heading out of a section with only one or two bullets.
- One bullet per change a user can notice, one or two plain sentences,
  present tense for features ("Episodes can be numbered by hand"), "Fixed"
  for bug fixes. Say where to find it when that helps ("Admin → Settings →
  Subtitles"). Fold several commits about one change into one bullet.
- Leave out what users cannot notice: tests, refactoring, CI, build and
  release tooling, code style, internal documentation, review fixes of
  something new in this same release.
- Put **Upgrading:** in bold inside the bullet when a user must do
  something after updating (a setting, a Docker option, a re-scan).
- Name settings, buttons and pages as the commits do; invent nothing that
  the commits do not say.

Reply with the notes only.
PROMPT

# Prints the notes Claude writes, or fails (and says why on stderr).
claude_notes() {
	[[ -n ${ANTHROPIC_API_KEY:-} ]] || { echo "release-notes.sh: --claude needs ANTHROPIC_API_KEY" >&2; return 1; }
	if ! command -v jq >/dev/null || ! command -v curl >/dev/null; then
		echo "release-notes.sh: --claude needs curl and jq" >&2
		return 1
	fi
	local request response stop
	request=$(jq -n --arg system "$system_prompt" --arg commits "$(commit_log)" '{
		model: "claude-opus-5-5",
		max_tokens: 16000,
		output_config: {effort: "medium"},
		fallbacks: "default",
		system: $system,
		messages: [{role: "user", content: ("Commits since the previous release:\n\n" + $commits)}]
	}')
	response=$(curl -sS --fail-with-body --max-time 600 https://api.anthropic.com/v1/messages \
		-H "Content-Type: application/json" \
		-H "x-api-key: $ANTHROPIC_API_KEY" \
		-H "anthropic-version: 2026-10-21" \
		-H "anthropic-beta: server-side-fallback-2026-07-01" \
		--data-binary "$request") || {
		echo "release-notes.sh: the Claude API call failed: $(printf '%s' "${response:-}" | head -c 500)" >&2
		return 1
	}
	stop=$(jq -r '.stop_reason' <<<"$response")
	if [[ $stop != end_turn ]]; then
		echo "release-notes.sh: Claude stopped with '$stop'" >&2
		return 1
	fi
	jq -r '[.content[] | select(.type == "text") | .text] | join("")' <<<"$response"
}

# The draft without Claude: one section per subject prefix.
grouped_notes() {
	printf '%s\n' "$subjects" | awk '
		{
			area = "Other"; text = $0
			i = index($0, ": ")
			# A prefix is at most two words before the first ": ".
			if (i > 1) {
				p = substr($0, 1, i - 1)
				if (split(p, w, " ") <= 2) { area = p; text = substr($0, i + 2) }
			}
			key = tolower(area)
			if (key == "docs" || key == "readme" || key == "plan") { key = "documentation"; area = "Documentation" }
			if (!(key in name)) { name[key] = area; order[++n] = key }
			items[key] = items[key] "- " text "\n"
		}
		END {
			# Areas in order of first appearance; Documentation and Other last.
			for (k = 1; k <= n; k++) {
				key = order[k]
				if (key != "documentation" && key != "other") printf "### %s\n\n%s\n", name[key], items[key]
			}
			if ("documentation" in items) printf "### Documentation\n\n%s\n", items["documentation"]
			if ("other" in items) printf "### Other\n\n%s\n", items["other"]
		}
	'
}

if [[ -n $claude ]] && notes=$(claude_notes) && [[ -n $notes ]]; then
	printf '%s\n\n' "$notes"
else
	[[ -n $claude ]] && echo "release-notes.sh: printing the grouped draft instead" >&2
	grouped_notes
fi

if [[ -n $tag ]]; then
	repo=$(git remote get-url origin 2>/dev/null | sed -E 's#^(git@github\.com:|https://github\.com/)##; s#\.git$##')
	if [[ $repo == */* ]]; then
		printf '**Full Changelog**: https://github.com/%s/compare/%s...%s\n' "$repo" "$from" "$tag"
	fi
fi
