# kugou-music-unlock-skill

酷狗加密音乐（`.kgg` / `.kgm` / `.kgma` / `.vpr`）批量解密 + 转「老音响兼容性最好」的 MP3 技能，
为 Termux / Android 环境编写（作者本机：Termux + KernelSU root）。

## 功能

- 从酷狗 Android App 的本地 MMKV 密钥库提取 KGG 解密密钥（root 只读，不修改 App 数据）
- KGG(v5) QMC2（RC4/MAP）+ KGM(v3) XOR 解密
- 批量转 MP3：**CBR 128kbps / 44100Hz / 立体声 / ID3v2.3**
- 全量校验：解码测试 + 格式统一检查
- 原文件只读不改，输出到独立目录

## 用法（Termux）

```bash
# 依赖：ffmpeg、go（可选，仓库不带预编译二进制）
apt-get install -y ffmpeg golang
git clone https://github.com/Longgekutta/kugou-music-unlock-skill.git \
  ~/.pi/agent/skills/kugou-music-unlock
bash ~/.pi/agent/skills/kugou-music-unlock/scripts/run_pipeline.sh \
  "/storage/emulated/0/Download/kgmusic/download/kgmusic" \
  "/storage/emulated/0/Download/kgmusic_mp3"
```

## 免责声明

仅供解密**你本人合法拥有/下载**的音乐文件，用于个人设备兼容播放。
所有处理均在本地离线完成，不上传任何文件或密钥。算法移植自开源项目
`skxxxkx666/Kugo-Music-Converter`、`onavcn/kugou-audio-unlock`（MIT）。
