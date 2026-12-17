---
name: kugou-music-unlock
description: 把酷狗音乐加密文件（.kgg / .kgm / .kgma / .vpr，酷狗 App 下载目录里的 .flac/.mp3 实际是加密壳）批量解密并转成最能兼容老音响的 MP3。当用户说"酷狗下载的歌放不出/音响不支持/批量转 MP3/解密 kgg kgm"或用 Termux 处理 /storage/emulated/0/Download/kgmusic 时使用。
---

# 酷狗加密音乐解密 + 批量转兼容 MP3（Termux / Android）

> 仓库: https://github.com/Longgekutta/kugou-music-unlock-skill

**一条命令**：

```bash
bash ~/.pi/agent/skills/kugou-music-unlock/scripts/run_pipeline.sh \
  "/storage/emulated/0/Download/kgmusic/download/kgmusic" \
  "/storage/emulated/0/Download/kgmusic_mp3"
```

需要 root（本机 KernelSU，`su -c` 可用）读取酷狗 App 的密钥库，**只读不改**；
需要 ffmpeg + go（`apt-get install -y ffmpeg golang`，见 `termux-linux-env` skill 的镜像/网络坑）。

## 实测工作流程（2026-12，299 首全部成功）

1. **先修 Termux 存储权限**（否则目录看起来是空的！）
   ```bash
   termux-setup-storage      # 弹出对话框点允许
   ```
   还要手动开「设置 → 应用 → Termux → 权限 → 所有文件访问权限（MANAGE_EXTERNAL_STORAGE）」。
   症状：`ls` 某些目录显示 `total 0`，连 DCIM/Camera 都空 → 就是没授权，不是文件不存在。
2. **看文件真实格式**：`od -A d -t x1z -N 96 文件` 看前 16 字节。酷狗加密文件 magic 固定为
   `7c d5 32 eb 86 02 7f 4b a8 af a6 8e 0f ff 99 14`，扩展名常常是假的（`.kgg.flac`）。
   偏移 0x10 处 u32 LE = headerLen（一般 1024），0x14 处 u32 LE = 加密版本：
   **5 = KGG（QMC2，要密钥）**，**3 = KGM（XOR 掩码，不需要密钥）**。
3. **提取密钥**（KGG 必需）：`python3 scripts/extract_keys.py ~/.kugou_skill/kgg.key`
   - 密钥在酷狗 App 的 MMKV 文件 `/data/data/com.kugou.android/files/mmkv/mggkey_multi_process`
     （MMKV 格式：8 字节头 + `[varint keyLen][32位hex哈希][varint blobLen][varint strLen][base64 ekey]`）
   - 用 `su -c cat` 读出来解析，输出 `哈希$ekey` 行格式的 `kgg.key`
   - 找不到就确认：酷狗装过且下载过歌、root 授权弹窗点了允许、文件是否在 `/data/user/0/...`
4. **解密**：`scripts/kggdec -in <源目录> -out <目录> -key kgg.key -j 8`
   - KGG(v5) 走 QMC2：ekey → base64 → TEA(32轮,CBC) 派生 512 字节 key → RC4 流解密（>300 字节用 RC4，否则 MAP）
   - KGM(v3) 走 XOR 掩码，filekey = header[0x1c:0x2c] + 0x00
   - 解密后按魔数识别真实格式：`fLaC`=flac、`OggS`=ogg(vorbis，MQ 常见)、`ID3`/`FF FB`=mp3
   - 算法来自开源：`skxxxkx666/Kugo-Music-Converter`、`onavcn/kugou-audio-unlock`（MIT）
5. **转 MP3**：`scripts/transcode.sh <解密目录> <输出目录>`
   - 目标：**MP3 CBR 128kbps / 44100Hz / 立体声 / ID3v2.3**（老音响兼容性最好）
   - 本来已是标准 mp3 的直接复制；源 OGG(Vorbis MQ 96k) 转 128k MP3 不损失
   - 文件名清理：去掉 `_MQ`、`(1)` 等；同名去重；输出到新目录，**绝不改原文件**
6. **校验**：`scripts/verify.sh <输出目录>`，要求：解码失败=0、全 mp3、全 44100、全立体声、无 <5s 的碎片

## 脚本清单

| 文件 | 作用 |
|---|---|
| `scripts/run_pipeline.sh <源> <输出>` | 一键：提密钥→解密→转 MP3→校验 |
| `scripts/extract_keys.py [输出]` | 从酷狗 MMKV 提密钥 → kgg.key |
| `scripts/kggdec` | KGG/KGM 解密器（aarch64 Termux 二进制） |
| `src/main.go` + `src/build.sh` | 上者的 Go 源码（算法移植，无外部依赖）；二进制丢了就 `bash src/build.sh` |
| `scripts/transcode.sh <解密目录> <输出>` | ffmpeg 并行转 MP3 |
| `scripts/verify.sh <输出>` | ffprobe + 全量解码校验 |

## 踩过的坑

- **/tmp 不可写** → 临时文件一律放 `~/dl` 或 `~/.kugou_skill`。
- **dpkg 卡在 conffile 提问**（openssl.cnf）→
  `DEBIAN_FRONTEND=noninteractive dpkg --force-confdef --force-confold --configure -a </dev/null`
  再 `apt-get install -y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold 包名 </dev/null`。
- **ffmpeg 报 `libssl.so.4 not found`** → `apt-get install -y --only-upgrade openssl`（dpkg 中断后先 `dpkg --configure -a`）。
- **KGG 的 QMC2 key 是 512 字节** → RC4 的 box 用 Go `byte(i)` 截断语义，n=512 时别当成 256；`getSegmentSkip` 里 seed=0 返回 0（避免 JS 除零 NaN）。
- **TEA 必须大端**（Go x/crypto/tea 是 BigEndian，32 轮 → 16 次循环，sum=delta*16）。
- **解密后的音频是 OGG 不是 FLAC**：酷狗 MQ 音质是 Vorbis 96k，别信文件名。
- **Android 16 分区存储**：没有「所有文件访问权限」时目录 ls 全是空（total 0），先解决权限再排查内容。
- 目录里可能同时有 `_MQ.kgg.flac` 和 `_MQ(1).kgg.flac` 重复下载（差 1 字节），按清理后的文件名去重即可。
- 用 root 读密钥库是只读操作（`su -c cat`），不要写入 /data/data；O(∩_∩)O 别把密钥文件提交到公开仓库。
