# Shared helpers for reading release notes, comparing versions and checking where the checkout stands.
# Sourced by scripts/note, scripts/note-check and scripts/release; not executable on its own. Shared with
# the release machinery of the owner's other apps.
#
# A note file is (release-notes/README.md):
#   tag: NEW|FIXED|INTERNAL
#   date: YYYY-MM-DD
#   order: <n>                   (optional: its place among the version's notes, set when they're reordered)
#   image: <file> <alt text>     (optional: a screenshot or GIF beside the note, for a big, visual feature)
#   <the text, one or more lines>

# shellcheck shell=bash

# The platforms with notes, and the name each goes by in tags, commits and summaries.
PLATFORMS_ALL="mac ios"
# Every app with notes: the Android app's are written and checked like the others', and released on their own
# (scripts/release android) or with the others (scripts/release all).
NOTE_PLATFORMS="mac ios android"
label() { case "$1" in mac) echo Mac ;; ios) echo iOS ;; android) echo Android ;; esac; }
# What people read for a release with no NEW or FIXED notes of its own.
NO_NOTES="Minor bug fixes."

note_tag() { head -n1 "$1" | sed -E 's/^tag:[[:space:]]*//' | tr '[:lower:]' '[:upper:]'; }
note_body() { tail -n +2 "$1" | sed -E '/^date:[[:space:]]*[0-9]{4}-[0-9]{2}-[0-9]{2}$/d; /^order:[[:space:]]*[0-9]+[[:space:]]*$/d; /^image:/d' | tr '\n' ' ' | sed -E 's/[[:space:]]+/ /g; s/^ +//; s/ +$//'; }
# A note's place, from its `order: <n>` line, or nothing.
note_order() { sed -nE 's/^order:[[:space:]]*([0-9]+)[[:space:]]*$/\1/p' "$1" | head -n1; }

# The notes in a directory, one path per line, in the order they're shown: those with an order line first, by
# it; then those with a picture, so a big feature leads; then by file name. Callers group them by tag.
sorted_notes() { # sorted_notes <dir>
  local f o i
  for f in "$1"/*.md; do
    [ -f "$f" ] || continue
    o=$(note_order "$f")
    if [ -z "$o" ]; then o=999999; fi
    if [ -n "$(note_image "$f")" ]; then i=0; else i=1; fi
    printf '%06d\t%s\t%s\t%s\n' "$((10#$o))" "$i" "$(basename "$f")" "$f"
  done | LC_ALL=C sort | cut -f4
}

# A note's image, from its `image: <file> <alt text>` line: "<file><TAB><alt text>", or nothing.
note_image() {
  awk '/^image:/ { sub(/^image:[ \t]*/, ""); f = $1; sub(/^[^ \t]+[ \t]*/, ""); sub(/[ \t]+$/, "")
    if (f != "") print f "\t" $0; exit }' "$1"
}

# Prints "[NEW] text" or "[FIXED] text", and nothing for INTERNAL or an empty note. INTERNAL is dropped here
# rather than by each caller, so nothing people see can carry one by accident. A note with an image adds
# "<TAB><path><TAB><alt text>", the path under release-notes/ of the folder the note is released from
# (<as>: mac/v2026.3.0 for a pending note being released; its own folder when left out).
render_visible() { # render_visible <file> [<as>]
  local t body img as="${2:-}"
  t=$(note_tag "$1")
  case "$t" in NEW | FIXED) ;; *) return 0 ;; esac
  body=$(note_body "$1")
  # `if`, not `[ -n ] &&`: as the last command, a false test would make the function return 1, and callers
  # use it in a command substitution, which `set -e` honours, so an empty NEW note would stop a release.
  [ -n "$body" ] || return 0
  img=$(note_image "$1")
  if [ -z "$img" ]; then printf '[%s] %s\n' "$t" "$body"; return 0; fi
  if [ -z "$as" ]; then as="$(basename "$(dirname "$(dirname "$1")")")/$(basename "$(dirname "$1")")"; fi
  printf '[%s] %s\t%s/%s\n' "$t" "$body" "$as" "$img"
}

# Reorders rendered lines so [NEW] sits above [FIXED].
new_first() {
  printf '%s' "$1" | grep '^\[NEW\] ' || true
  printf '%s' "$1" | grep '^\[FIXED\] ' || true
}

# The visible notes in a directory, rendered and NEW first, one per line (no trailing newline). <as> is
# render_visible's.
render_dir() { # render_dir <dir> [<as>]
  local f line lines=""
  while IFS= read -r f; do
    line=$(render_visible "$f" "${2:-}")
    if [ -n "$line" ]; then lines+="$line"$'\n'; fi
  done < <(sorted_notes "$1")
  new_first "$lines"
}

# A version's summary (release-notes/<platform>/v<ver>.md): every note in <dir>, INTERNAL included, since
# the summary is for the people making the app, under "## New", "## Fixed" and "## Internal" headings, by file
# name within a section, and a section only when it has notes. A note's image follows it, as Markdown with its
# path from release-notes/<platform>/.
render_consolidated_lines() { # render_consolidated_lines <dir>
  local t f heading first=1 items img
  for t in NEW FIXED INTERNAL; do
    items=""
    while IFS= read -r f; do
      [ "$(note_tag "$f")" = "$t" ] || continue
      items+="- $(note_body "$f")"$'\n'
      img=$(note_image "$f")
      if [ -n "$img" ]; then items+="  ![${img#*$'\t'}]($(basename "$1")/${img%%$'\t'*})"$'\n'; fi
    done < <(sorted_notes "$1")
    [ -n "$items" ] || continue
    heading=$(tag_heading "$t")
    if [ "$first" = 1 ]; then first=0; else echo; fi
    printf '## %s\n\n%s' "$heading" "$items"
  done
}

# The heading a tag's notes go under: New, Fixed, Internal.
tag_heading() { case "$1" in NEW) echo New ;; FIXED) echo Fixed ;; INTERNAL) echo Internal ;; esac; }

# The texts of the rendered lines ("[NEW] text") with one tag, one per line, without the tag (an image's
# fields stay on the end, after a tab).
lines_with_tag() { # lines_with_tag <TAG> <rendered lines>
  printf '%s\n' "$2" | sed -nE "s/^\[$1\] //p"
}

# Rendered lines as plain text in sections: "New" then its notes as "• text", a blank line, "Fixed" and its
# notes. A section only when it has notes; no trailing blank line.
lines_to_text() { # lines_to_text <rendered lines>
  local t items out=""
  for t in NEW FIXED; do
    items=$(lines_with_tag "$t" "$1")
    [ -n "$items" ] || continue
    [ -z "$out" ] || out+=$'\n\n'
    # Text has no room for an image: cut -f1 drops it.
    out+="$(tag_heading "$t")"$'\n'"$(printf '%s\n' "$items" | cut -f1 | sed 's/^/• /')"
  done
  printf '%s' "$out"
}

# Cuts text to a limit, ending it with … where it's cut. The file it goes into ends in a newline, which
# counts too.
fit_to_limit() { # fit_to_limit <limit> <text>
  if [ "${#2}" -gt "$(($1 - 1))" ]; then printf '%s\n…' "${2:0:$(($1 - 10))}"; else printf '%s' "$2"; fi
}

html_escape() { sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

# Rendered lines ("[NEW] text") as HTML for Sparkle's update window (and the GitHub Release): a heading for
# each tag with notes (<h4>New</h4>, <h4>Fixed</h4>), each followed by its list. A note's image is under its
# text, from the repo at <ref> (the release's tag), which is public once the release is pushed.
lines_to_html() { # lines_to_html <rendered lines> [<ref>]
  local t items base
  base="https://raw.githubusercontent.com/${HMK_RELEASE_REPO:-homegrownsw/hammock}/${2:-main}/release-notes"
  for t in NEW FIXED; do
    items=$(lines_with_tag "$t" "$1")
    [ -n "$items" ] || continue
    echo "<h4>$(tag_heading "$t")</h4>"
    echo "<ul>"
    printf '%s\n' "$items" | html_escape | awk -F '\t' -v base="$base" '{
      if (NF < 3) { print "<li>" $1 "</li>"; next }
      alt = $3; gsub(/"/, "\\&quot;", alt)
      printf "<li>%s<br><img src=\"%s/%s\" alt=\"%s\" style=\"max-width: 100%%\"></li>\n", $1, base, $2, alt
    }'
    echo "</ul>"
  done
}

# Each app's version, from apple/iOS/Config/Version.xcconfig: YYYY.N.P, the year, its Nth joint release of both
# apps, and a patch (the Mac's releases between joint ones, or an iPhone hotfix).
version_file() { echo "$1/apple/iOS/Config/Version.xcconfig"; } # version_file <repo-root>
version_key() { case "$1" in mac) echo HAMMOCK_MAC_VERSION ;; ios) echo HAMMOCK_IOS_VERSION ;; android) echo HAMMOCK_ANDROID_VERSION ;; esac; }
read_version() { # read_version <repo-root> <mac|ios>
  sed -nE "s/^$(version_key "$2") = ([^ ]+).*$/\1/p" "$(version_file "$1")"
}
write_version() { # write_version <repo-root> <mac|ios> <x.y.z>
  local f
  f=$(version_file "$1")
  sed -i.bak -E "s/^$(version_key "$2") = .*/$(version_key "$2") = $3/" "$f" && rm -f "$f.bak"
  [ "$(read_version "$1" "$2")" = "$3" ] || { echo "Couldn't set the $(label "$2") version in $f." >&2; return 1; }
}

version_ok() { printf '%s' "$1" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; }
version_gt() { [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -n1)" = "$1" ]; }

# A version's family, the joint release it belongs to: 2026.1.3 → 2026.1.
version_family() { echo "${1%.*}"; }
# The next patch: 2026.1.3 → 2026.1.4.
next_patch() { echo "$(version_family "$1").$((${1##*.} + 1))"; }
# The next joint release after the two apps' versions: this year's next N (2026.1.3 and 2026.1.0 → 2026.2.0), or
# <year>.1.0 in a new year. HMK_RELEASE_YEAR stands in for the year (the tests).
next_joint() { # next_joint <mac version> <ios version>
  local year="${HMK_RELEASE_YEAR:-$(date +%Y)}" n=0 v m
  for v in "$1" "$2"; do
    [ "${v%%.*}" = "$year" ] || continue
    m=${v#*.}; m=${m%%.*}
    if [ "$m" -gt "$n" ]; then n=$m; fi
  done
  echo "$year.$((n + 1)).0"
}
# Whether an app has a release of a version: a tag <Label>-v<version>-r<n>.
is_released() { # is_released <repo-root> <mac|ios> <version>
  [ -n "$(git -C "$1" tag -l "$(label "$2")-v$3-r*")" ]
}
# The note directories of a family's versions, newest first: release-notes/<app>/v2026.1.*/.
family_dirs() { # family_dirs <repo-root> <mac|ios> <family>
  local d
  for d in "$1/release-notes/$2/v$3".*/; do
    if [ -d "$d" ]; then echo "${d%/}"; fi
  done | sort -V -r
}

# The GitHub issue a branch is for, from branch names shaped <name>/<n>-<slug> (sam/44-updates → 44).
# Prints nothing when the branch doesn't match.
infer_issue() { # infer_issue <repo-root>
  git -C "$1" rev-parse --abbrev-ref HEAD 2>/dev/null |
    sed -nE 's|^[^/]+/([0-9]+)-.+$|\1|p'
}

# Preflight for the scripts that commit and push a release straight to main.
#
# A release is cut from a clean checkout exactly level with origin/main, because the commit and tag are made
# before the push: if the push were rejected, the script would stop half-done with a tagged release that was
# never published, and the next run would count that tag. Behind would cut stale code with stale notes;
# ahead would sweep unreviewed work into the release.
#
# It checks the commit, not the branch name, so a detached HEAD passes when it's on origin/main. Another
# named branch is refused even when level, because the commit would move that branch. HMK_RELEASE_BRANCH
# names a worktree's branch to allow (it must still be level with origin/main): the release commit is then
# pushed as HEAD:main, and the branch is left a commit or two ahead, as if main had been merged into it.
require_level_with_origin_main() { # require_level_with_origin_main <repo-root>
  local root="$1" branch counts behind ahead
  branch=$(git -C "$root" rev-parse --abbrev-ref HEAD)
  if [ "$branch" != main ] && [ "$branch" != HEAD ] && [ "$branch" != "${HMK_RELEASE_BRANCH:-}" ]; then
    echo "Releases are cut from main (this checkout is on '$branch'; HMK_RELEASE_BRANCH=$branch allows it)." >&2
    return 1
  fi
  # ALLOW_PENDING_EDITS=1: but for the pending notes, which an approved release carries as the person edited them.
  if [ -n "$(git -C "$root" status --porcelain --untracked-files=all |
    if [ -n "${ALLOW_PENDING_EDITS:-}" ]; then grep -vE '^.. "?release-notes/(mac|ios|android)/pending/[^/]+\.md"?$'; else cat; fi)" ]; then
    echo "The working tree isn't clean; commit or stash first." >&2
    return 1
  fi
  git -C "$root" fetch --quiet origin main
  git -C "$root" fetch --tags --quiet
  git -C "$root" rev-parse -q --verify refs/remotes/origin/main >/dev/null ||
    { echo "No origin/main to compare with; check the remote." >&2; return 1; }
  counts=$(git -C "$root" rev-list --left-right --count origin/main...HEAD)
  behind=${counts%%[[:space:]]*}
  ahead=${counts##*[[:space:]]}
  if [ "$behind" -eq 0 ] && [ "$ahead" -eq 0 ]; then return 0; fi
  if [ "$behind" -ne 0 ] && [ "$ahead" -ne 0 ]; then
    echo "HEAD has diverged from origin/main (${behind} behind, ${ahead} ahead)." >&2
  elif [ "$behind" -ne 0 ]; then
    echo "HEAD is ${behind} commit(s) behind origin/main: a release now would ship stale code and notes." >&2
  else
    echo "HEAD is ${ahead} commit(s) ahead of origin/main: push them first, so the release is reviewed code." >&2
  fi
  echo "Update first:  git pull --rebase origin main" >&2
  return 1
}

# The notes of a version's family (2026.1.*), rendered, newest first: the earlier releases a release comes
# after.
render_family() { # render_family <repo-root> <mac|ios> <family>
  local d r lines=""
  while IFS= read -r d; do
    [ -n "$d" ] || continue
    r=$(render_dir "$d")
    if [ -n "$r" ]; then lines+="$r"$'\n'; fi
  done < <(family_dirs "$1" "$2" "$3")
  new_first "$lines"
}

# ---- reviewing a release's notes (scripts/release-review) ---------------------------------------------------------
# Before a release is cut, the person running it reads its pending notes and may edit them: in one document
# holding every note (notes_doc), opened in an editor, then read back into the pending files (apply_notes_doc).

# An app's pending notes for a person to read before the release: under New, Fixed and Internal headings,
# each note's text wrapped to the terminal.
print_pending() { # print_pending <pending dir>
  local t f width items first=1
  width=$(($(tput cols 2>/dev/null || echo 100) - 6))
  if [ "$width" -gt 100 ]; then width=100; elif [ "$width" -lt 40 ]; then width=40; fi
  for t in NEW FIXED INTERNAL; do
    items=""
    while IFS= read -r f; do
      [ "$(note_tag "$f")" = "$t" ] || continue
      items+="$(note_body "$f" | fold -s -w "$width" | sed -e 's/ *$//' -e '1s/^/  • /' -e '2,$s/^/    /')"$'\n'
    done < <(sorted_notes "$1")
    [ -n "$items" ] || continue
    if [ "$first" = 1 ]; then first=0; else echo; fi
    if [ "$t" = INTERNAL ]; then echo "Internal (never shown to people)"; else tag_heading "$t"; fi
    printf '%s' "$items"
  done
  if [ "$first" = 1 ]; then echo "  (no notes)"; fi
}

# Opens a file in a Hammock editor pane beside this one, and waits until the pane is closed. Prints the pane.
edit_in_pane() { # edit_in_pane <file>
  local pane
  pane=$(hmk edit "$1") || return 1
  echo "$pane"
  while hmk edit --read "$pane" >/dev/null 2>&1; do sleep 1; done
}

# Every pending note of the apps, as one document to edit: each note under a "=== <app>/<file>" line, as its
# file has it (tag, date, text), New, then Fixed, then Internal. Lines starting with # are guidance, left out
# when it's read back.
notes_doc() { # notes_doc <repo-root> <apps> <title>
  local root="$1" p t f
  cat <<DOC
# $3
#
# Each note is under its "=== app/file" line, as its file has it: its tag (NEW, FIXED or INTERNAL), the date
# it was written, then its text. NEW and FIXED are read by the people using Hammock; INTERNAL never leaves
# the repo.
#
#   Change a note: edit its text or its tag.
#   Merge notes into one: put the text in one of them and delete the others, their "===" lines and all.
#   Drop a note: delete it. Add one: a new "=== mac/a-short-name.md" (or ios/) line, a tag, and its text.
#   Reorder them: move a note, "===" line and all. They're released in the order they're in here.
#   A note's "image: <file> <alt text>" line shows a picture beside it in pending/; keep it with the note.
#
# Lines starting with # are left out. Save, then close this pane (or your editor) to carry on.
DOC
  for p in $2; do
    for t in NEW FIXED INTERNAL; do
      while IFS= read -r f; do
        [ "$(note_tag "$f")" = "$t" ] || continue
        printf '\n=== %s/%s\n' "$p" "$(basename "$f")"
        # Without its order line: its place in the document is its order.
        awk '!/^order:[ \t]*[0-9]+[ \t]*$/' "$f"
      done < <(sorted_notes "$root/release-notes/$p/pending")
    done
  done
}

# Note file names read from stdin, grouped New, Fixed, Internal as they're shown, keeping their order within
# each.
by_tag() { # by_tag <dir>
  local names t n
  names=$(cat)
  for t in NEW FIXED INTERNAL; do
    while IFS= read -r n; do
      if [ -n "$n" ] && [ "$(note_tag "$1/$n")" = "$t" ]; then echo "$n"; fi
    done <<<"$names"
  done
}

# Gives the notes in <dir> (each starting tag:, date:) order lines for the order <names> has them in, unless
# that's the order they'd be shown in without them, so a document read back unmoved adds none.
place_notes() { # place_notes <dir> <names, one per line>
  local want have n i=0
  want=$(printf '%s\n' "$2" | by_tag "$1")
  have=$(sorted_notes "$1" | sed 's|.*/||' | by_tag "$1")
  [ "$want" != "$have" ] || return 0
  while IFS= read -r n; do
    i=$((i + 1))
    awk -v o="$i" '{ print } NR == 2 { print "order: " o }' "$1/$n" >"$1/$n.new" && mv "$1/$n.new" "$1/$n"
  done <<<"$want"
}

# Reads a document notes_doc wrote, once edited, back into the apps' pending notes: each "=== app/file"
# note becomes that file (a missing .md added, a missing date today's), and a note no longer in it is
# deleted. The notes keep the order they're in (place_notes). Nothing changes if anything in it is wrong; it says what on stderr and returns 1.
apply_notes_doc() { # apply_notes_doc <doc> <repo-root> <apps>
  local doc="$1" root="$2" apps="$3" stage p f name content tag rest date body bad=0 today
  stage=$(mktemp -d)
  for p in $apps; do mkdir -p "$stage/$p"; done
  awk -v stage="$stage" -v apps=" $apps " '
    function fail(msg) { printf "line %d: %s\n", NR, msg > "/dev/stderr"; bad = 1 }
    /^#/ { next }
    /^===/ {
      h = $0; sub(/^===[ \t]*/, "", h); sub(/[ \t]+$/, "", h)
      if (h !~ /\.md$/) h = h ".md"
      cur = ""; skip = 1
      if (h !~ /^[a-z]+\/[a-z0-9][a-z0-9-]*\.md$/) { fail("\"" $0 "\" should name a note, like === mac/a-short-name.md"); next }
      app = h; sub(/\/.*/, "", app)
      if (index(apps, " " app " ") == 0) { fail(h " is for an app this release isn'\''t of"); next }
      if (h in seen) { fail(h " is in here twice"); next }
      seen[h] = 1; cur = stage "/" h; skip = 0
      printf "" > cur
      print h > (stage "/.sequence")
      next
    }
    {
      if (cur != "") { print > cur; next }
      if (!skip && $0 ~ /[^ \t]/) fail("this text isn'\''t under a \"=== app/file\" line")
    }
    END { exit bad }
  ' "$doc" || bad=1
  today=$(date +%F)
  for f in "$stage"/*/*.md; do
    [ -f "$f" ] || continue
    name=${f#"$stage"/}
    # Without the blank lines before and after it.
    content=$(awk '{ l[NR] = $0 } NF { if (!a) a = NR; b = NR } END { if (a) for (i = a; i <= b; i++) print l[i] }' "$f")
    tag=$(printf '%s\n' "$content" | head -n1 | sed -nE 's/^tag:[[:space:]]*([A-Za-z]+)[[:space:]]*$/\1/p' | tr '[:lower:]' '[:upper:]')
    case "$tag" in
      NEW | FIXED | INTERNAL) ;;
      *) echo "$name: its first line should be its tag: tag: NEW, tag: FIXED or tag: INTERNAL" >&2; bad=1; continue ;;
    esac
    rest=$(printf '%s\n' "$content" | tail -n +2)
    date=$(printf '%s\n' "$rest" | head -n1 | sed -nE 's/^date:[[:space:]]*([0-9]{4}-[0-9]{2}-[0-9]{2})[[:space:]]*$/\1/p')
    if [ -n "$date" ]; then body=$(printf '%s\n' "$rest" | tail -n +2); else date=$today; body=$rest; fi
    # An order line typed in is dropped: a note's place in the document is its order (place_notes).
    body=$(printf '%s\n' "$body" | awk '!/^order:[ \t]*[0-9]+[ \t]*$/')
    if ! printf '%s' "$body" | grep -q '[^[:space:]]'; then echo "$name has no text" >&2; bad=1; continue; fi
    printf 'tag: %s\ndate: %s\n%s\n' "$tag" "$date" "$(printf '%s\n' "$body" | sed -e '/[^[:space:]]/,$!d')" >"$f"
  done
  if [ "$bad" != 0 ]; then rm -rf "$stage"; return 1; fi
  touch "$stage/.sequence"
  for p in $apps; do
    place_notes "$stage/$p" "$(sed -n "s|^$p/||p" "$stage/.sequence")"
    mkdir -p "$root/release-notes/$p/pending"
    for f in "$root/release-notes/$p/pending"/*.md; do
      if [ -f "$f" ]; then rm -f "$f"; fi
    done
    for f in "$stage/$p"/*.md; do
      if [ -f "$f" ]; then cp "$f" "$root/release-notes/$p/pending/"; fi
    done
  done
  rm -rf "$stage"
}
