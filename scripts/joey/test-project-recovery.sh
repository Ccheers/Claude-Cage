#!/usr/bin/env bash
# 显式验收：首次构建测试客机需要 Docker Hub 和 Debian 软件源。
set -euo pipefail
cd "$(dirname "$0")/../.."

endpoint=${DOCKER_HOST:-$(docker context inspect --format '{{.Endpoints.docker.Host}}')}
[[ $endpoint == unix://* ]] || { echo '仅允许使用本机 Unix socket Docker 引擎' >&2; exit 1; }
unset DOCKER_CONTEXT
export DOCKER_HOST="$endpoint"
tmp=$(mktemp -d)
image="joey-project-recovery:$(basename "$tmp" | tr '[:upper:]' '[:lower:]')"
cid=
cleanup() {
    if [[ -n $cid ]]; then docker rm -f "$cid" >/dev/null; fi
    docker image rm "$image" >/dev/null 2>&1 || :
    rm -f -- "$tmp/client" "$tmp/client.pub" "$tmp/known_hosts" "$tmp/ssh.config"
    rmdir -- "$tmp"
}
trap cleanup EXIT

# 空构建上下文，不传入仓库、配置文件或测试密钥。
docker build -t "$image" - <<'DOCKERFILE'
FROM debian:bookworm-slim
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends openssh-server sshfs fuse3 sudo python3 util-linux \
    && rm -rf /var/lib/apt/lists/* /etc/ssh/ssh_host_* \
    && mkdir -p /run/sshd && useradd -m -s /bin/bash -p x cage-test \
    && echo 'cage-test ALL=(root) NOPASSWD: /usr/bin/mkdir, /usr/bin/chown, /usr/bin/umount' > /etc/sudoers.d/cage-test \
    && echo user_allow_other >> /etc/fuse.conf
RUN echo 'cage-test ALL=(root) NOPASSWD: /usr/bin/python3 -I *, /usr/bin/sshfs' >> /etc/sudoers.d/cage-test \
    && chmod 0440 /etc/sudoers.d/cage-test && visudo -cf /etc/sudoers
CMD ["sh","-ec","ssh-keygen -A >/dev/null; exec /usr/sbin/sshd -D -e -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no -o PermitRootLogin=no -o AllowUsers=cage-test"]
DOCKERFILE

ssh-keygen -q -t ed25519 -N '' -f "$tmp/client"
cid=$(docker run -d --cap-add SYS_ADMIN --device /dev/fuse -p 127.0.0.1::22 "$image")
docker exec -i "$cid" sh -ec 'cd /home/cage-test; install -d -m 700 -o cage-test -g cage-test .ssh; install -m 600 -o cage-test -g cage-test /dev/stdin .ssh/authorized_keys' < "$tmp/client.pub"
port=$(docker port "$cid" 22/tcp)
[[ $port == 127.0.0.1:* ]]
port=${port##*:}
for ((i=0; i<50; i++)); do
    if docker exec "$cid" test -s /etc/ssh/ssh_host_ed25519_key.pub; then break; fi
    sleep 0.1
done
printf '[127.0.0.1]:%s %s\n' "$port" "$(docker exec "$cid" cat /etc/ssh/ssh_host_ed25519_key.pub)" > "$tmp/known_hosts"
cat > "$tmp/ssh.config" <<EOF
Host *
    HostName 127.0.0.1
    User cage-test
    Port $port
    IdentityFile "$tmp/client"
    UserKnownHostsFile "$tmp/known_hosts"
    GlobalKnownHostsFile /dev/null
    StrictHostKeyChecking yes
    BatchMode yes
    IdentitiesOnly yes
    IdentityAgent none
EOF

ssh -F "$tmp/ssh.config" fixture 'test -c /dev/fuse && test "$(id -un)" = cage-test'
tags=$(awk '/^TAGS := / {print $3}' Makefile)
[[ -n $tags ]]
CGO_ENABLED=1 JOEY_RECOVERY_FIXTURE="$tmp/ssh.config" go test \
    -tags "$tags,joey_sshfs_integration" -count=1 -timeout=2m -v \
    -run '^TestJoeyProjectRecoveryRealSSHFS$' ./internal/workbench
