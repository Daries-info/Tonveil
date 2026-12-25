#!/usr/bin/env bash
# End-to-end check against a running server: management API, a DJ sending with
# djclient and a listener checked with curl and ffmpeg.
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

setting() { sed -n "s/^$1=//p" .env 2>/dev/null | tail -1; }
port="$(setting API_PORT)"
base="${BASE_URL:-https://127.0.0.1:${port:-9443}/api/v1}"
key="${API_KEY:-$(setting ADMIN_API_KEY)}"
[ -n "$key" ] || { echo "no API key: set API_KEY or ADMIN_API_KEY in .env" >&2; exit 2; }
tools="${TOOLS:-docker compose -f docker-compose.dev.yml exec -T -e TONVEIL_DJ_PASSWORD app}"

body="$(mktemp)"
stream=""
dj=""
# drop PATH deletes a test object; used after a failure.
drop() {
	curl -sk -o /dev/null -X DELETE "$base$1" -H @<(printf 'Authorization: Bearer %s\n' "$key") || true
}
cleanup() {
	[ -z "$stream" ] || drop "/streams/$stream"
	[ -z "$dj" ] || drop "/djs/$dj"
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
echo "all checks passed"
