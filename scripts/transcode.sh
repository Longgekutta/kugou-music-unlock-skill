#!/data/data/com.termux/files/usr/bin/bash
# 把解密后的音频批量转成最低兼容性 MP3:
#   CBR 128kbps / 44100Hz / 立体声 / ID3v2.3
# 用法: transcode.sh <解密输出目录> <最终MP3目录> [并发数]
set -u
SRC="${1:?用法: transcode.sh <解密输出目录> <最终MP3目录> [并发数]}"
OUT="${2:?用法: transcode.sh <解密输出目录> <最终MP3目录> [并发数]}"
JOBS="${3:-6}"
mkdir -p "$OUT"

one() {
  local f="$1"
  local base="${f##*/}" ext="${base##*.}" name="${f%.*}"
  name="${name##*/}"
  # 清理文件名: 去掉 _MQ / _SQ / _HQ / (1) 等后缀
  name="${name%_MQ}"; name="${name%_SQ}"; name="${name%_HQ}"; name="${name%_ZQ}"
  name="${name%(1)}"
  local target="$OUT/$name.mp3"

  if [ -e "$target" ]; then
    echo "SKIP(已存在): $name.mp3"
    return 0
  fi

  if [ "$ext" = "mp3" ]; then
    # 酷狗 MQ 的 mp3 本身就是 44100/立体声/128k，直接复制
    cp -f "$f" "$target" && echo "COPY: $name.mp3"
    return 0
  fi

  local tmp="$OUT/.tmp_$$_$name.mp3"
  if ffmpeg -hide_banner -loglevel error -y -i "$f" \
      -vn -map_metadata 0 \
      -c:a libmp3lame -b:a 128k -ar 44100 -ac 2 \
      -id3v2_version 3 \
      "$tmp" 2>>"$OUT/.transcode.log"; then
    mv -f "$tmp" "$target"
    echo "OK: $name.mp3"
  else
    echo "FAIL: $base"
    rm -f "$tmp"
  fi
}
export -f one
export SRC OUT

ls -1 "$SRC" | tr '\n' '\0' | xargs -0 -P "$JOBS" -I{} bash -c 'one "$SRC/{}"'
