#!/bin/sh
# Connects this personal computer (macOS / Linux) to Iridium using a zero-dependency script
# (files, shell commands, and interactive PTY terminals) locked to the issuing user.
# Automatically stops any running legacy `iridium computer` processes/services first.
#
# Usage:
#   curl -fsSL '<origin>/connect.sh' | sh -s -- '<origin>' '<code>' [--no-service] [--no-shell] [--name '<name>']
set -eu

default_origin='{{ORIGIN}}'
service=1
shell_on=1
name=""
origin=""
code=""
while [ $# -gt 0 ]; do
	case "$1" in
	--no-service|--foreground) service=0 ;;
	--service) service=1 ;;
	--no-shell) shell_on=0 ;;
	--shell) shell_on=1 ;;
	--name)
		shift
		[ $# -gt 0 ] && name="$1"
		;;
	--name=*) name="${1#--name=}" ;;
	*)
		if [ -z "$origin" ]; then
			origin="$1"
		elif [ -z "$code" ]; then
			code="$1"
		fi
		;;
	esac
	shift
done
[ -z "$origin" ] && origin="$default_origin"
origin=$(printf '%s' "$origin" | sed 's:/*$::')

if [ -z "$origin" ] || [ -z "$code" ]; then
	echo "用法: curl -fsSL '${default_origin}/connect.sh' | sh -s -- '<地址>' '<接入码>' [--no-service] [--no-shell] [--name '<名称>']" >&2
	exit 2
fi

if ! command -v python3 >/dev/null 2>&1; then
	echo "需要 python3（系统自带，用于 WebSocket 与交互终端），未找到 python3。" >&2
	exit 1
fi

stop_legacy_ir() {
	# Stop legacy `iridium computer` / `ir computer` user services and processes without touching
	# any local Iridium server daemon (`iridium serve`).
	case "$(uname -s)" in
	Linux)
		if command -v systemctl >/dev/null 2>&1; then
			for unit in $(systemctl --user list-unit-files --no-legend 2>/dev/null | awk '{print $1}' | grep -E '^iridium-(computer|join)-.*\.service$' || true); do
				systemctl --user disable --now "$unit" >/dev/null 2>&1 || true
				rm -f "$HOME/.config/systemd/user/$unit" 2>/dev/null || true
			done
			systemctl --user daemon-reload >/dev/null 2>&1 || true
		fi
		;;
	Darwin)
		for plist in "$HOME"/Library/LaunchAgents/*iridium*computer*.plist "$HOME"/Library/LaunchAgents/*iridium*join*.plist; do
			[ -e "$plist" ] || continue
			launchctl unload "$plist" >/dev/null 2>&1 || true
			rm -f "$plist" 2>/dev/null || true
		done
		;;
	esac
	if command -v pkill >/dev/null 2>&1; then
		pkill -TERM -f '(^|/)(iridium|ir)[[:space:]]+computer([[:space:]]|$)' >/dev/null 2>&1 || true
		pkill -TERM -f '(^|/)(iridium|ir)[[:space:]]+join([[:space:]]|$)' >/dev/null 2>&1 || true
	fi
}

echo "正在停止旧版 iridium 电脑连接进程（如有）..."
stop_legacy_ir

state_dir="${XDG_DATA_HOME:-$HOME/.local/share}/iridium-connect"
mkdir -p "$state_dir"
chmod 700 "$state_dir"

agent="$state_dir/agent.py"
echo "下载轻量连接脚本..."
curl -fsSL "${origin}/connect.py" -o "${agent}.tmp"
chmod 700 "${agent}.tmp"
mv -f "${agent}.tmp" "$agent"

set -- pair "$origin" "$code"
[ "$shell_on" -eq 0 ] && set -- "$@" --no-shell
[ -n "$name" ] && set -- "$@" --name "$name"
cfg=$(python3 "$agent" "$@")
key=$(basename "$cfg" .json)
py=$(command -v python3)

# Stop any prior script agent/service for this server before starting the new one.
if [ -f "$state_dir/${key}.pid" ]; then
	old_pid=$(cat "$state_dir/${key}.pid" 2>/dev/null || true)
	[ -n "$old_pid" ] && kill "$old_pid" >/dev/null 2>&1 || true
	rm -f "$state_dir/${key}.pid" 2>/dev/null || true
fi
case "$(uname -s)" in
Linux)
	if command -v systemctl >/dev/null 2>&1; then
		unit="iridium-connect-${key}.service"
		systemctl --user stop "$unit" >/dev/null 2>&1 || true
		if [ "$service" -eq 0 ]; then
			systemctl --user disable "$unit" >/dev/null 2>&1 || true
			rm -f "$HOME/.config/systemd/user/$unit" 2>/dev/null || true
			systemctl --user daemon-reload >/dev/null 2>&1 || true
		fi
	fi
	;;
Darwin)
	plist="$HOME/Library/LaunchAgents/ltd.kumo.iridium-connect.${key}.plist"
	if [ -e "$plist" ]; then
		launchctl unload "$plist" >/dev/null 2>&1 || true
		[ "$service" -eq 0 ] && rm -f "$plist" 2>/dev/null || true
	fi
	;;
esac

if [ "$service" -eq 0 ]; then
	echo "已配对完成，正在前台运行连接（不注册为后台服务；按 Ctrl+C 停止）..."
	exec "$py" "$agent" run "$cfg"
fi

case "$(uname -s)" in
Linux)
	if command -v systemctl >/dev/null 2>&1 && systemctl --user status >/dev/null 2>&1; then
		unit_dir="$HOME/.config/systemd/user"
		mkdir -p "$unit_dir"
		unit="iridium-connect-${key}.service"
		cat >"$unit_dir/$unit" <<EOF
[Unit]
Description=Iridium personal computer connector (${origin})
After=network-online.target

[Service]
ExecStart=${py} ${agent} run ${cfg}
Restart=always
RestartSec=3

[Install]
WantedBy=default.target
EOF
		systemctl --user daemon-reload
		systemctl --user enable --now "$unit"
		echo "已通过 systemd 用户服务启动并保持后台连接 (${unit})。"
		exit 0
	fi
	;;
Darwin)
	plist_dir="$HOME/Library/LaunchAgents"
	mkdir -p "$plist_dir"
	label="ltd.kumo.iridium-connect.${key}"
	plist="$plist_dir/${label}.plist"
	cat >"$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>${label}</string>
  <key>ProgramArguments</key>
  <array>
    <string>${py}</string>
    <string>${agent}</string>
    <string>run</string>
    <string>${cfg}</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>${state_dir}/${key}.log</string>
  <key>StandardErrorPath</key><string>${state_dir}/${key}.log</string>
</dict>
</plist>
EOF
	launchctl unload "$plist" >/dev/null 2>&1 || true
	launchctl load -w "$plist"
	echo "已通过 launchd 启动并保持后台连接 (${label})。"
	exit 0
	;;
esac

nohup "$py" "$agent" run "$cfg" >"$state_dir/${key}.log" 2>&1 </dev/null &
echo $! >"$state_dir/${key}.pid"
echo "已在后台启动连接（日志: $state_dir/${key}.log）。"
