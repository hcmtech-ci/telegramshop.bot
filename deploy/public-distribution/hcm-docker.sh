#!/bin/sh
set -eu
file=${HCM_COMPOSE_FILE:-compose.hcm.yaml}
compose() { docker compose -f "$file" "$@"; }
case "${1:-help}" in
  start) compose up -d --no-deps hcm ;;
  stop|restart)
    printf 'Type CONFIRM to %s HCM: ' "$1"; read -r answer
    [ "$answer" = CONFIRM ] || exit 1
    compose "$1" hcm ;;
  status) compose ps hcm ;;
  version) compose exec -T hcm /hcm --version ;;
  info) docker version --format '{{.Server.Version}}'; compose ps hcm ;;
  logs) printf '%s\n' 'Use restricted Docker logs through your approved redaction process; raw logs may contain sensitive data.' ;;
  help|--help|-h) printf '%s\n' 'hcm-docker.sh start|stop|restart|status|version|info|logs|help' ;;
  *) printf '%s\n' 'Unsupported: use the authorized Web console or reviewed, digest-pinned container recovery procedure.' >&2; exit 2 ;;
esac
