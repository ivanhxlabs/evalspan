#!/bin/bash
set -euo pipefail

sudo apt-get install -y --no-install-recommends zsh bubblewrap socat
printf '%s\n' 'abi <abi/4.0>,' 'include <tunables/global>' \
	'profile bwrap /usr/bin/bwrap flags=(unconfined) {' '  userns,' '  include if exists <local/bwrap>' '}' |
	sudo tee /etc/apparmor.d/bwrap >/dev/null
sudo apparmor_parser -r /etc/apparmor.d/bwrap
bwrap --unshare-all --die-with-parent --ro-bind / / true
