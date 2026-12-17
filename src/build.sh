#!/data/data/com.termux/files/usr/bin/bash
# 编译 kggdec (需要 go: apt-get install -y golang)
set -e
cd "$(dirname "$0")"
go build -o ../scripts/kggdec .
echo "built: ../scripts/kggdec"
