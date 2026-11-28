#!/usr/bin/env bash
# Compares the clock of this Mac with the clocks of the three nodes (TASK-014
# Design decision 2026-11-28; the cause behind the 2026-11-27 incident where two
# nodes were 1 h 12 min behind after the Mac slept). It only READS: `date` and
# the time-sync state over ssh. It never sets a clock; the command that fixes a
# node is printed for you to run on that node (Playbook §7.4·§7.5).
#
#   scripts/clock-check.sh
#
# Run it on the Mac. ssh asks for the password of NODE_USER on each node (no key
# or password is stored or taken as an argument). The offset is the node's
# clock minus the Mac's, measured around the ssh call so its latency does not
# count; a few seconds' error is the ssh round trip.
#
# Environment
#   NODES      node addresses, default "192.168.64.11 192.168.64.12 192.168.64.13"
#   NODE_USER  ssh user, default leeon
#   MAX_OFFSET seconds of difference that still count as agreeing, default 5
#   SSH_CMD    ssh command, default "ssh -o ConnectTimeout=5"
set -uo pipefail

NODES=${NODES:-"192.168.64.11 192.168.64.12 192.168.64.13"}
NODE_USER=${NODE_USER:-leeon}
MAX_OFFSET=${MAX_OFFSET:-5}
SSH_CMD=${SSH_CMD:-ssh -o ConnectTimeout=5}

printf 'Mac        %s   (date -u)\n\n' "$(date -u '+%Y-%m-%d %H:%M:%S UTC')"
printf '%-16s %-9s %-20s %s\n' "node" "offset" "NTP synchronized" "time"

bad=0
for ip in $NODES; do
	t1=$(date +%s)
	# SC2086: SSH_CMD is a command with options. SC2016: the remote shell expands the quoted part.
	# shellcheck disable=SC2086,SC2016
	out=$($SSH_CMD "$NODE_USER@$ip" 'echo "$(date -u +%s) $(date -u "+%Y-%m-%d %H:%M:%S") $(timedatectl show -p NTPSynchronized --value 2>/dev/null || echo unknown)"' 2>/dev/null)
	t2=$(date +%s)
	if [ -z "$out" ]; then
		printf '%-16s %-9s %-20s %s\n' "$ip" "?" "?" "no answer (ssh failed)"
		bad=$((bad + 1))
		continue
	fi
	epoch=${out%% *}
	rest=${out#* }
	ntp=${rest##* }
	stamp=${rest% *}
	offset=$((epoch - (t1 + t2) / 2))
	abs=${offset#-}
	flag=""
	if [ "$abs" -gt "$MAX_OFFSET" ]; then
		flag="  <-- OFF"
		bad=$((bad + 1))
	fi
	printf '%-16s %+7ds %-20s %s UTC%s\n' "$ip" "$offset" "$ntp" "$stamp" "$flag"
done

echo
if [ "$bad" -eq 0 ]; then
	echo "OK: every node agrees with the Mac within ${MAX_OFFSET}s."
	exit 0
fi
cat <<TXT
$bad node(s) off or not reachable. Nothing was changed. To bring a node back, run
this ON THAT NODE (one node at a time, then check 'sudo k3s kubectl get nodes'):

  sudo systemctl restart systemd-timesyncd
  sleep 5; date -u

If the node cannot reach a time server, set it by hand from the Mac's date -u:

  sudo date -u -s "YYYY-MM-DD HH:MM:SS"

Then run this script again. While the Mac sleeps the VMs stop and their clocks
fall behind: keep it awake during an experiment (caffeinate -dims).
TXT
exit 1
