# 065: network per session

**Proves:** two `claude` sessions running at once each show only their own sites, and the settings
file each launch gets is private and gone afterwards.

About one minute, with two short real calls on your login. It needs the installed gateway, and a
terminal opened after `gateway install`. Paste this:

```sh
(
t=check-$(date +%s); ui=http://127.0.0.1:7199; f=~/.local/state/llm-gateway/launches
count() { echo $(($(ls "$f" 2>/dev/null | wc -l))); }
sites() {
  id=$(curl -s "$ui/api/sessions?q=$t-$1" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
  echo $(curl -s "$ui/api/sessions/$id/view" | grep -o '"host":"example[^"]*"' | sort -u | cut -d'"' -f4)
}
cd "$(mktemp -d)" || exit; was=$(count); most=0; private=yes
claude -p "This is $t-a. Run this with Bash: curl -s -o /dev/null https://example.com; sleep 10" --allowedTools Bash </dev/null >a.txt 2>&1 & a=$!
claude -p "This is $t-b. Run this with Bash: curl -s -o /dev/null https://example.org; sleep 10" --allowedTools Bash </dev/null >b.txt 2>&1 & b=$!
while kill -0 $a 2>/dev/null || kill -0 $b 2>/dev/null; do
  n=$(($(count) - was)); [ $n -gt $most ] && most=$n
  ls -l "$f" 2>/dev/null | grep '^-' | grep -vq '^-rw-------' && private=no
  sleep 1
done
sleep 3
got="A: $(sites a) | B: $(sites b) | settings files: $most, private: $private, left: $(($(count) - was))"
echo "$got"
if [ "$got" = "A: example.com | B: example.org | settings files: 2, private: yes, left: 0" ]; then echo PASS; else echo FAIL; tail -n 5 a.txt; tail -n 5 b.txt; fi
)
```

It ends with `PASS`, or with `FAIL` and what the two sessions said: those lines are all that is
needed to look into it. Another `claude` that starts or ends meanwhile changes the number of
files, so run it again then.

**Result:** 2026-12-25, on a Mac with the user's own sandbox and the gateway's both on, with the
longer check that stood here before: two sessions at once each got their own sites, the files were
`-rw-------` and gone afterwards, and the hooks arrived. Its other steps (the old function,
suspend and close, a folder that cannot be written, bash 3.2) were not run on a Mac by hand.
