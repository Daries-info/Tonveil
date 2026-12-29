#!/usr/bin/env bash
# End-to-end check against a running server: management API, a DJ sending with
# djclient, upload, import folder and AutoDJ, listeners in all formats checked
# with curl and ffmpeg, and their statistics, a file replacement, the command
# line tool and a backup. It creates the storage location e2e-<pid> and the import folder
# e2e-in-<pid> below the media root of the app; the empty directories stay
# behind. The settle time of imports is lowered and set back afterwards.
#
# The backup is only checked on a server without one, as it cannot be taken
# back: it stays configured, without a schedule, with the folder e2e-<pid> and
# the passphrase "e2e backup passphrase".
#
#   docker compose -f docker-compose.dev.yml up -d
#   scripts/e2e.sh
#
# Uses ADMIN_API_KEY from .env. Once the database holds an admin key, pass one:
#   API_KEY=tv_... scripts/e2e.sh
#
# djclient and ffmpeg run in the dev container. Elsewhere set TOOLS to a command
# prefix that provides Go, ffmpeg and the sources ("env" runs them locally).
set -euo pipefail
cd "$(dirname "$0")/.."

setting() { [ ! -f .env ] || sed -n "s/^$1=//p" .env | tail -1; }
port="$(setting API_PORT)"
base="${BASE_URL:-https://127.0.0.1:${port:-9443}/api/v1}"
key="${API_KEY:-$(setting ADMIN_API_KEY)}"
[ -n "$key" ] || { echo "no API key: set API_KEY or ADMIN_API_KEY in .env" >&2; exit 2; }
tools="${TOOLS:-docker compose -f docker-compose.dev.yml exec -T -e TONVEIL_DJ_PASSWORD -e TONVEIL_URL -e TONVEIL_API_KEY -e TONVEIL_FINGERPRINT app}"

body="$(mktemp)"
stream=""
dj=""
playlist=""
extras=() # further playlists
location=""
folder=""
settle=""
titles=()
# drop PATH deletes a test object; used after a failure.
drop() {
	curl -sk -o /dev/null -X DELETE "$base$1" -H @<(printf 'Authorization: Bearer %s\n' "$key") || true
}
# restore_settle sets the settle time of imports back.
restore_settle() {
	[ -z "$settle" ] || curl -sk -o /dev/null -X PATCH "$base/settings" -H @<(printf 'Authorization: Bearer %s\n' "$key") \
		-H 'Content-Type: application/json' --data "{\"import_settle_seconds\":$settle}" || true
}
cleanup() {
	[ -z "$folder" ] || drop "/import-folders/$folder"
	restore_settle
	[ -z "$stream" ] || drop "/streams/$stream"
	[ -z "$dj" ] || drop "/djs/$dj"
	[ -z "$playlist" ] || drop "/playlists/$playlist"
	for extra in "${extras[@]}"; do drop "/playlists/$extra"; done
	for title in "${titles[@]}"; do drop "/media/$title?delete_file=true"; done
	[ -z "$location" ] || drop "/storage-locations/$location?remove_media=true"
	rm -f "$body"
}
trap cleanup EXIT

# call METHOD PATH EXPECTED_STATUS [JSON]
# -k because the first certificate is self-signed. The key is passed through a
# file descriptor so it never shows up in the process list.
call() {
	local status
	status="$(curl -sk -o "$body" -w '%{http_code}' -X "$1" "$base$2" \
		-H @<(printf 'Authorization: Bearer %s\n' "$key") \
		${4:+-H 'Content-Type: application/json' --data "$4"})"
	if [ "$status" != "$3" ]; then
		echo "FAIL $1 $2: status $status, expected $3" >&2
		cat "$body" >&2
		exit 1
	fi
	echo "ok   $1 $2 -> $status"
}

# field NAME[.NAME] prints a value of the last answer.
field() {
	python3 -I -c '
import json, sys
value = json.load(open(sys.argv[1]))
for name in sys.argv[2].split("."):
    value = value[name]
print(str(value).lower() if isinstance(value, bool) else value)' "$body" "$1"
}

# expect NAME VALUE checks a field of the last answer.
expect() {
	local got
	got="$(field "$1")"
	if [ "$got" != "$2" ]; then
		echo "FAIL $1 is '$got', expected '$2'" >&2
		cat "$body" >&2
		exit 1
	fi
	echo "ok   $1 = $2"
}

fail() {
	echo "FAIL $*" >&2
	exit 1
}

for _ in $(seq 1 120); do
	curl -sk --max-time 2 "$base/health" >/dev/null 2>&1 && break
	sleep 2
done

call GET /health 200
call GET /me 200
call GET /tls 200
fingerprint="$(field fingerprint_sha256)"
call POST /streams 201 '{"name":"e2e"}'
stream="$(field id)"
dj_port="$(field dj_port)"
listener_port="$(field listener_port)"
echo "     stream $stream, ports: dj $dj_port, listener $listener_port"
call PATCH "/streams/$stream" 200 '{"name":"e2e renamed"}'
export TONVEIL_DJ_PASSWORD="e2e-password-$$"
call POST /djs 201 "{\"username\":\"e2e-$$\",\"display_name\":\"E2E DJ\",\"password\":\"$TONVEIL_DJ_PASSWORD\"}"
dj="$(field id)"
call PUT "/streams/$stream/djs/$dj" 204
call GET "/streams/$stream/djs" 200

call POST "/streams/$stream/start" 200
expect running true
expect program silence
host="127.0.0.1"
if command -v ss >/dev/null; then
	echo "     listening on: $(ss -Hltn "( sport = :$dj_port or sport = :$listener_port )" | awk '{print $4}' | tr '\n' ' ')"
fi
curl -s "http://$host:$listener_port/status" | grep -q '"on_air":false' || fail "status over HTTP"
echo "ok   status over HTTP"
curl -sk "https://$host:$listener_port/status" | grep -q '"name":"e2e renamed"' || fail "status over HTTPS"
echo "ok   status over HTTPS"

# Listens long enough to show up in the statistics at the end.
curl -s -o /dev/null --max-time 15 "http://$host:$listener_port/stream?format=opus" &

$tools go build -o /tmp/djclient ./cmd/djclient
$tools ffmpeg -hide_banner -loglevel error -y -f lavfi -i sine=frequency=440:duration=20 /tmp/e2e.wav
send() {
	$tools /tmp/djclient -url "wss://$host:$dj_port/live" -user "e2e-$$" -fingerprint "$fingerprint" \
		-title "E2E title" /tmp/e2e.wav
}
send &
sender=$!
sleep 6
call GET "/streams/$stream/status" 200
expect program dj
expect dj.state live
expect title "E2E title"

probe="$($tools ffprobe -v error -show_entries stream=codec_name,sample_rate,bit_rate -of csv=p=0 "http://$host:$listener_port/stream?bitrate=192")"
[ "$probe" = "mp3,48000,192000" ] || fail "listener gets $probe"
echo "ok   listener gets MP3, 48 kHz, 192 kbit/s"
volume="$($tools ffmpeg -hide_banner -nostdin -tls_verify 0 -i "https://$host:$listener_port/stream" -t 3 -af volumedetect -f null - 2>&1 |
	sed -n 's/.*max_volume: \(-\{0,1\}[0-9]*\).*/\1/p')"
[ "${volume:--99}" -gt -30 ] || fail "the tone of the DJ is not heard (peak ${volume:-none} dB)"
echo "ok   the tone of the DJ is heard over HTTPS (peak $volume dB)"
# curl ends with "timeout" on an endless stream, so only grep decides.
{ curl -s --max-time 3 -H 'Icy-MetaData: 1' "http://$host:$listener_port/stream" || true; } |
	grep -a "StreamTitle='E2E title';" >/dev/null || fail "the title is not in the stream"
echo "ok   the title is in the stream"

for format in aac opus; do
	probe="$($tools ffprobe -v error -show_entries stream=codec_name,sample_rate -of csv=p=0 \
		"http://$host:$listener_port/stream?format=$format&bitrate=256")"
	[ "$probe" = "$format,48000" ] || fail "$format listener gets $probe"
	volume="$($tools ffmpeg -hide_banner -nostdin -i "http://$host:$listener_port/stream?format=$format" -t 3 \
		-af volumedetect -f null - 2>&1 | sed -n 's/.*max_volume: \(-\{0,1\}[0-9]*\).*/\1/p')"
	[ "${volume:--99}" -gt -30 ] || fail "no tone in $format (peak ${volume:-none} dB)"
	echo "ok   the tone of the DJ is heard as $format"
done
{ curl -s --max-time 3 -H 'Icy-MetaData: 1' "http://$host:$listener_port/stream?format=aac" || true; } |
	grep -a "StreamTitle='E2E title';" >/dev/null || fail "the title is not in the AAC stream"
echo "ok   the title is in the AAC stream"
call PATCH "/streams/$stream" 200 '{"listener_formats":["mp3"]}'
status="$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 "http://$host:$listener_port/stream?format=aac" || true)"
[ "$status" = 400 ] || fail "a format that is not offered gets $status"
echo "ok   a format that is not offered is refused"
call PATCH "/streams/$stream" 200 '{"listener_formats":["mp3","aac","opus"]}'

wait "$sender" || fail "djclient"
echo "ok   djclient sent the file and signed off"
sleep 3 # the rest of the buffer still plays
call GET "/streams/$stream/status" 200
expect dj.state none
expect program silence

send &
sender=$!
sleep 4
call POST "/streams/$stream/dj/disconnect" 204 '{"block_seconds":0}'
if wait "$sender"; then
	fail "a disconnected djclient must end with an error"
fi
echo "ok   djclient was disconnected"

# upload NAME FREQUENCY stores a title of 15 seconds. curl reads all of it from
# the pipe first, so it can send the length.
upload() {
	local status
	status="$($tools ffmpeg -hide_banner -loglevel error -f lavfi -i "sine=frequency=$2:duration=15" -f mp3 - |
		curl -sk -o "$body" -w '%{http_code}' -X POST "$base/media?filename=E2E+-+$1.mp3&location_id=$location" \
			-H @<(printf 'Authorization: Bearer %s\n' "$key") -H 'Content-Type: audio/mpeg' --data-binary @-)"
	[ "$status" = 201 ] || fail "upload $1: status $status $(cat "$body")"
	titles+=("$(field id)")
	echo "ok   uploaded $1"
}

# wait_for NAME VALUE [TRIES] reads the status until the field has the value.
wait_for() {
	local got=""
	for _ in $(seq 1 "${3:-60}"); do
		call GET "/streams/$stream/status" 200 >/dev/null
		got="$(field "$1" 2>/dev/null || true)"
		[ "$got" != "$2" ] || break
		sleep 0.5
	done
	[ "$got" = "$2" ] || fail "$1 is '$got', waited for '$2': $(cat "$body")"
	echo "ok   $1 = $2"
}

$tools mkdir "/media/e2e-$$"
call POST /storage-locations 201 "{\"name\":\"e2e-$$\",\"path\":\"e2e-$$\",\"reserve_mb\":0}"
location="$(field id)"
upload First 500
upload Second 700
for title in "${titles[@]}"; do
	for _ in $(seq 1 60); do
		call GET "/media/$title" 200 >/dev/null
		[ "$(field state)" = pending ] || break
		sleep 1
	done
	expect state ready
done
# A file put into an import folder becomes a title and leaves the folder.
$tools mkdir "/media/e2e-in-$$"
call GET /settings 200
settle="$(field import_settle_seconds)"
call PATCH /settings 200 '{"import_settle_seconds":1}'
call POST /import-folders 201 "{\"name\":\"e2e-$$\",\"path\":\"e2e-in-$$\"}"
folder="$(field id)"
$tools ffmpeg -hide_banner -loglevel error -y -f lavfi -i sine=frequency=900:duration=5 "/media/e2e-in-$$/E2E - Imported-$$.mp3"
call POST /import-folders/run 202
for _ in $(seq 1 60); do
	call GET "/media?q=Imported-$$&state=ready" 200 >/dev/null
	[ "$(field total)" = 0 ] || break
	sleep 1
done
expect total 1
imported="$(python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1]))["items"][0]["id"])' "$body")"
titles+=("$imported")
call GET "/media/$imported" 200
expect artist E2E
expect path "$imported.mp3"
left="$($tools find "/media/e2e-in-$$" -type f)"
[ -z "$left" ] || fail "left in the import folder: $left"
echo "ok   the file left the import folder"
call DELETE "/import-folders/$folder" 204
folder=""
restore_settle
settle=""

# Without an own base playlist the default playlist plays, with all music.
call PATCH "/streams/$stream" 200 '{"autodj_enabled":true}'
wait_for program autodj
expect track.source autodj
call PATCH "/streams/$stream" 200 '{"autodj_enabled":false}'
call POST "/streams/$stream/autodj/skip" 204
wait_for program silence

call POST /playlists 201 "{\"name\":\"e2e-$$\",\"kind\":\"tracks\",\"media_ids\":[\"${titles[0]}\",\"${titles[1]}\"]}"
playlist="$(field id)"

call PATCH "/streams/$stream" 200 "{\"autodj_enabled\":true,\"base_playlist_id\":\"$playlist\"}"
wait_for program autodj
expect track.title First
wait_for title "E2E - First"
{ curl -s --max-time 3 -H 'Icy-MetaData: 1' "http://$host:$listener_port/stream" || true; } |
	grep -a "StreamTitle='E2E - First';" >/dev/null || fail "the title of the AutoDJ is not in the stream"
echo "ok   the listener sees the title of the AutoDJ"

# An action that names something else than what is there does nothing.
nobody="00000000-0000-0000-0000-000000000000"
call GET "/streams/$stream/status" 200
playback="$(field track.playback_id)"
call POST "/streams/$stream/autodj/skip" 409 "{\"playback_id\":\"$nobody\"}"
expect error.code changed
sleep 1
call GET "/streams/$stream/status" 200
expect track.playback_id "$playback"

# A DJ waits for the end of the title and hands back to the AutoDJ. The pipe
# fails if djclient fails or shows no countdown.
$tools /tmp/djclient -url "wss://$host:$dj_port/live" -user "e2e-$$" -fingerprint "$fingerprint" \
	-title "E2E live" /tmp/e2e.wav 2>&1 | grep 'on air in about\|on air in etwa' >/dev/null &
sender=$!
wait_for dj.state waiting
expect program autodj
call POST "/streams/$stream/dj/on-air" 409 "{\"dj_id\":\"$nobody\"}"
expect error.code changed
call POST "/streams/$stream/dj/disconnect" 409 "{\"dj_id\":\"$nobody\"}"
expect error.code changed
call POST "/streams/$stream/dj/disconnect" 409 "{\"dj_id\":\"$dj\",\"dj_state\":\"live\"}"
expect error.code changed
wait_for dj.state live
expect program dj
wait "$sender" || fail "djclient, or it showed no countdown"
echo "ok   djclient counted down, sent and signed off"
wait_for program autodj
expect track.title Second

playback="$(field track.playback_id)"
call POST "/streams/$stream/autodj/skip" 204 "{\"playback_id\":\"$playback\"}"
sleep 2
call GET "/streams/$stream/history" 200
python3 -I -c '
import json, sys
entries = json.load(open(sys.argv[1]))["items"]
sources = {e["source"] for e in entries}
assert sources == {"autodj", "dj"}, entries' "$body" || fail "history: $(cat "$body")"
echo "ok   the history has the AutoDJ and the DJ"

# A restart continues the title.
call GET "/streams/$stream/status" 200
title="$(field track.media_id)"
sleep 6
call POST "/streams/$stream/restart" 200
wait_for track.media_id "$title"
position="$(field track.position_ms)"
[ "$position" -ge 7000 ] || fail "the title started over at $position ms"
echo "ok   the title continues at $position ms after a restart"

# A schedule, a crossfade and an insert.
upload Jingle 1100
call PATCH "/media/${titles[-1]}" 200 '{"type":"jingle"}'
call POST /playlists 201 "{\"name\":\"e2e-show-$$\",\"kind\":\"tracks\",\"media_ids\":[\"${titles[1]}\"]}"
show="$(field id)"
extras+=("$show")
call POST /playlists 201 "{\"name\":\"e2e-jingles-$$\",\"kind\":\"tracks\",\"media_ids\":[\"${titles[-1]}\"]}"
jingles="$(field id)"
extras+=("$jingles")
call PATCH "/streams/$stream" 200 '{"crossfade_ms":2000}'
call POST "/streams/$stream/schedules" 201 "{\"name\":\"show\",\"playlist_id\":\"$show\"}"
schedule="$(field id)"
for _ in $(seq 1 60); do
	call GET "/media/${titles[-1]}" 200 >/dev/null
	[ "$(field state)" = pending ] || break
	sleep 1
done
call POST "/streams/$stream/autodj/skip" 204
wait_for track.schedule_id "$schedule"
sleep 30 # two titles of 15 seconds, overlapping
call GET "/streams/$stream/history" 200
python3 -I -c '
import json, sys
from datetime import datetime
entries = list(reversed(json.load(open(sys.argv[1]))["items"]))
start = lambda e: datetime.fromisoformat(e["started_at"].replace("Z", "+00:00")).timestamp() * 1000
overlaps = [start(a) + a["played_ms"] - start(b) for a, b in zip(entries, entries[1:])]
assert any(1500 <= o <= 2500 for o in overlaps), overlaps' "$body" || fail "no crossfade: $(cat "$body")"
echo "ok   the titles of the schedule are crossfaded"
call POST "/streams/$stream/inserts" 201 "{\"name\":\"jingles\",\"playlist_id\":\"$jingles\",\"every_songs\":1}"
insert="$(field id)"
wait_for track.insert_id "$insert" 120
expect track.source insert

wait_for track.source autodj
call GET "/streams/$stream/history" 200
grep -q '"source":"insert"' "$body" || fail "no insert in the history: $(cat "$body")"
echo "ok   the history has the insert"

grep -q '"media_type":"jingle"' "$body" || fail "no jingle in the history: $(cat "$body")"
call GET "/streams/$stream/history?exclude_media_type=jingle,ad" 200
python3 -I -c '
import json, sys
types = {e["media_type"] for e in json.load(open(sys.argv[1]))["items"]}
assert types == {"music", None}, types' "$body" || fail "history without jingles: $(cat "$body")"
echo "ok   the history without the jingles"

call GET "/media/${titles[0]}" 200
expect rotation_level low
call PUT "/media/${titles[0]}/rotation" 200 '{"segments":[{"days":2,"level":"high"}]}'
call GET "/media/${titles[0]}" 200
expect rotation_level high

# Written once a minute.
for _ in $(seq 1 90); do
	call GET "/streams/$stream/statistics?interval=day" 200 >/dev/null
	python3 -I -c '
import json, sys
items = json.load(open(sys.argv[1]))["items"]
sys.exit(0 if sum(i["sessions"] for i in items) >= 1 and sum(i["bytes"] for i in items) > 0 else 1)' "$body" && break
	sleep 1
done
[ "$(python3 -I -c 'import json, sys; print(sum(i["sessions"] for i in json.load(open(sys.argv[1]))["items"]) >= 1)' "$body")" = True ] ||
	fail "no listener in the statistics: $(cat "$body")"
echo "ok   the statistics have the listeners"
call GET "/streams/$stream/statistics?interval=hour&group_by=format" 200
grep -q '"format":"opus"' "$body" || fail "no Opus listener in the statistics: $(cat "$body")"
echo "ok   the statistics show the format"
call GET /geoip 200

# A new file behind a title: the entry stays, the old file is gone.
status="$($tools ffmpeg -hide_banner -loglevel error -f lavfi -i sine=frequency=1300:duration=15 -f mp3 - |
	curl -sk -o "$body" -w '%{http_code}' -X PUT "$base/media/${titles[1]}/file?filename=better.mp3" \
		-H @<(printf 'Authorization: Bearer %s\n' "$key") -H 'Content-Type: audio/mpeg' --data-binary @-)"
[ "$status" = 200 ] || fail "replacement: status $status $(cat "$body")"
expect id "${titles[1]}"
expect path "${titles[1]}~1.mp3"
expect title Second
expect state ready
[ -z "$($tools find "/media/e2e-$$" -name "${titles[1]}.mp3")" ] || fail "the old file is still there"
echo "ok   the file of a title was replaced"

# The command line tool, with the key in the environment.
export TONVEIL_URL="${base%/api/v1}" TONVEIL_API_KEY="$key" TONVEIL_FINGERPRINT="$fingerprint"
$tools go build -o /tmp/tonveil ./cmd/tonveil
# The output is taken whole: grep -q ends early, which would break the pipe.
output=$($tools /tmp/tonveil status) || fail "tonveil status"
grep -q "e2e renamed" <<<"$output" || fail "tonveil status: $output"
output=$($tools /tmp/tonveil streams status "e2e renamed") || fail "tonveil streams status"
grep -q "^program" <<<"$output" || fail "tonveil streams status: $output"
echo "ok   the command line tool"

call GET /backup 200
if [ "$(field configured)" = false ]; then
	$tools sh -c 'printf "e2e backup passphrase\n" >/tmp/e2e.pass'
	$tools /tmp/tonveil backup set --target folder --path "e2e-$$" --locations "e2e-$$" \
		--passphrase-file /tmp/e2e.pass >/dev/null
	$tools /tmp/tonveil backup run --wait
	[ "$($tools /tmp/tonveil backup snapshots | wc -l)" = 2 ] || fail "no snapshot"
	$tools go run ./cmd/server restore -verify -from "e2e-$$" -passphrase-file /tmp/e2e.pass ||
		fail "the backup does not verify"
	$tools /tmp/tonveil backup set --locations all >/dev/null
	echo "ok   backup to a folder, read back and checked"
else
	echo "skip backup: one is configured"
fi

call POST "/streams/$stream/stop" 200
expect running false
if curl -s --max-time 2 "http://$host:$listener_port/status" >/dev/null; then
	fail "the listener port is still open"
fi
echo "ok   the ports are closed"
call GET /audit 200
call DELETE "/djs/$dj" 204
dj=""
call DELETE "/streams/$stream" 204
stream=""
call DELETE "/playlists/$playlist" 204
playlist=""
for extra in "${extras[@]}"; do call DELETE "/playlists/$extra" 204; done
extras=()
for title in "${titles[@]}"; do call DELETE "/media/$title?delete_file=true" 204; done
titles=()
call DELETE "/storage-locations/$location" 204
location=""
echo "all checks passed"
