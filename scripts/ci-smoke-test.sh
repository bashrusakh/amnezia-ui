#!/bin/sh
# Validate the shipped files and execute the binary without starting AWG.
set -eu
image=${1:?image required}
docker run --rm --entrypoint /bin/sh "$image" -ec '
  test -x /opt/amnezia/bin/awg-panel
  test -x /opt/amnezia/start.sh
  test -x /usr/local/bin/replace-vars
  test -s /opt/amnezia/upstream/template.conf
  test -s /opt/amnezia/upstream/configure_container.sh
  code=0
  /opt/amnezia/bin/awg-panel --help || code=$?
  test "$code" = 2
'
