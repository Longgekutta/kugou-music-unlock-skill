#!/data/data/com.termux/files/usr/bin/bash
# 一键流水线: 酷狗加密音乐 -> 兼容性最好的 MP3
# 用法: run_pipeline.sh <源目录> <输出MP3目录>
set -u
SKILL_DIR="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT_DIR="$SKILL_DIR/scripts"
SRC="${1:?用法: run_pipeline.sh <源目录> <输出MP3目录>}"
OUT="${2:?用法: run_pipeline.sh <源目录> <输出MP3目录>}"
WORK="$HOME/.kugou_skill"
KEY="$WORK/kgg.key"
DEC="$WORK/decoded"
JOBS="${JOBS:-$(nproc 2>/dev/null || echo 6)}"

mkdir -p "$WORK" "$DEC" "$OUT"

command -v ffmpeg >/dev/null || { echo "缺少 ffmpeg，请先: apt-get install -y ffmpeg"; exit 1; }

# 1) 二进制不存在则编译
if [ ! -x "$SCRIPT_DIR/kggdec" ]; then
  echo "== 编译 kggdec =="
  (cd "$SKILL_DIR/src" && go build -o "$SCRIPT_DIR/kggdec" .) || exit 1
fi

# 2) 提取密钥
echo "== 1/4 提取酷狗密钥 =="
python3 "$SCRIPT_DIR/extract_keys.py" "$KEY" || exit 1

# 3) 解密
echo "== 2/4 解密 =="
ls -1 "$SRC" >/dev/null 2>&1 || { echo "源目录无法读取: $SRC (检查 Termux 所有文件访问权限)"; exit 1; }
"$SCRIPT_DIR/kggdec" -in "$SRC" -out "$DEC" -key "$KEY" -j "$JOBS" | tail -20

# 4) 转 MP3
echo "== 3/4 转 MP3 (CBR128/44.1k/立体声/ID3v2.3) =="
bash "$SCRIPT_DIR/transcode.sh" "$DEC" "$OUT" "$JOBS" | awk '/^OK/{ok++} /^COPY/{cp++} /^SKIP/{sk++} /^FAIL/{fail++; print} END{printf "转码: OK=%d COPY=%d SKIP=%d FAIL=%d\n", ok+0, cp+0, sk+0, fail+0}'

# 5) 校验
echo "== 4/4 校验 =="
bash "$SCRIPT_DIR/verify.sh" "$OUT"
