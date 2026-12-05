#!/bin/sh
set -eu

case ${1-} in
    ''|-*) set -- ixoss "$@" ;;
esac

exec "$@"
