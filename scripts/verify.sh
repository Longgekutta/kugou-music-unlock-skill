#!/data/data/com.termux/files/usr/bin/bash
# 全量校验 MP3: 解码是否正常 / 格式是否统一
# 用法: verify.sh <MP3目录>
set -u
DIR="${1:?用法: verify.sh <MP3目录>}"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
TMP="$(mktemp -d "$HOME/.verify.XXXXXX")"

check_one() {
  f="$1"
  info=$(ffprobe -v error -select_streams a:0 -show_entries stream=codec_name,sample_rate,channels,bit_rate -of csv=p=0 "$f" 2>/dev/null)
  dur=$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$f" 2>/dev/null)
  if ffmpeg -v error -i "$f" -f null - >/dev/null 2>&1; then ok=1; else ok=0; fi
  echo "$ok|$info|$dur|$f"
}
export -f check_one

ls -1 "$DIR" | grep -i '\.mp3$' | tr '\n' '\0' | \
  xargs -0 -P 8 -I{} bash -c 'check_one "$0/{}"' "$DIR" > "$TMP/result.txt" 2>&1

total=$(wc -l < "$TMP/result.txt")
bad=$(grep -c '^0|' "$TMP/result.txt" || true)
nonmp3=$(awk -F'|' '$2 !~ /^mp3,/' "$TMP/result.txt" | wc -l)
non441=$(awk -F'|' '$2 !~ /,44100,/' "$TMP/result.txt" | wc -l)
nonst=$(awk -F'|' '$2 !~ /,2,/' "$TMP/result.txt" | wc -l)
short=$(awk -F'|' '$3+0 < 5' "$TMP/result.txt" | wc -l)
totaldur=$(awk -F'|' '{s+=$3} END {printf "%.2f", s/3600}' "$TMP/result.txt")

echo "总数: $total"
echo "解码失败: $bad"
echo "非 mp3: $nonmp3"
echo "非 44100Hz: $non441"
echo "非立体声: $nonst"
echo "时长异常(<5s): $short"
echo "总时长: ${totaldur} 小时"
[ "$bad$nonmp3$non441$nonst$short" = "00000" ] && echo "✅ 全部通过" || { echo "❌ 有问题:"; grep '^0|' "$TMP/result.txt" | head; }
rm -rf "$TMP"
