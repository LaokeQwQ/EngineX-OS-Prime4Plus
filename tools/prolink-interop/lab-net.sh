#!/bin/sh
set -eu
BR=brpl-interop
ENGINE_NS=prolink-interop-engine
SIM_NS=prolink-interop-sim
PY_NS=prolink-interop-py
cleanup_ns() {
  ip netns del "$1" 2>/dev/null || true
}
cleanup_link() {
  ip link del "$1" 2>/dev/null || true
}
case "${1:-}" in
setup)
  cleanup_ns "$ENGINE_NS"
  cleanup_ns "$SIM_NS"
  cleanup_ns "$PY_NS"
  ip link show "$BR" >/dev/null 2>&1 || ip link add "$BR" type bridge
  ip link set "$BR" up
  for spec in engine:10.77.0.1/24 sim:10.77.0.2/24 py:10.77.0.3/24; do
    name=${spec%%:*}
    addr=${spec#*:}
    case "$name" in
      engine) ns=$ENGINE_NS; host=vethengh; peer=vethengp ;;
      sim) ns=$SIM_NS; host=vethsimh; peer=vethsimp ;;
      py) ns=$PY_NS; host=vethpyh; peer=vethpyp ;;
    esac
    ip netns add "$ns"
    ip link add "$host" type veth peer name "$peer"
    ip link set "$peer" netns "$ns"
    ip link set "$host" master "$BR"
    ip link set "$host" up
    ip netns exec "$ns" ip link set lo up
    ip netns exec "$ns" ip link set "$peer" name eth0
    ip netns exec "$ns" ip link set eth0 up
    ip netns exec "$ns" ip addr add "$addr" dev eth0
  done
  ip addr add 10.77.0.254/24 dev "$BR" 2>/dev/null || true
  echo "bridge=$BR engine=$ENGINE_NS:10.77.0.1 sim=$SIM_NS:10.77.0.2 py=$PY_NS:10.77.0.3"
  ;;
down)
  cleanup_ns "$ENGINE_NS"
  cleanup_ns "$SIM_NS"
  cleanup_ns "$PY_NS"
  ip addr del 10.77.0.254/24 dev "$BR" 2>/dev/null || true
  ip link set "$BR" down 2>/dev/null || true
  ip link del "$BR" type bridge 2>/dev/null || true
  ;;
status)
  ip -br link show "$BR" 2>/dev/null || true
  ip netns list | rg 'prolink-interop' || true
  for ns in "$ENGINE_NS" "$SIM_NS" "$PY_NS"; do
    ip netns exec "$ns" ip -br addr 2>/dev/null || true
  done
  ;;
*)
  echo "usage: $0 setup|down|status" >&2
  exit 2
  ;;
esac
