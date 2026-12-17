#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""从酷狗 App 的 MMKV 密钥库中提取 KGG 解密密钥，输出 kgg.key。

用法:
    python3 extract_keys.py [输出路径]            # 默认 ~/.kugou_skill/kgg.key

原理:
    酷狗 Android 客户端把 KGG 文件的 ekey 存在
    /data/data/com.kugou.android/files/mmkv/mggkey_multi_process
    (MMKV 格式: 头 8 字节 + 若干条 [varint keyLen][key][varint blobLen][varint strLen][ekey]).
    读取需要 root (本机 KernelSU 可用 `su -c`)。只读，不修改 App 数据。

输出格式: 每行 `<32位hex哈希>$<base64 ekey>`，与开源 unpack 工具的 kgg.key 一致。
"""
import os
import re
import subprocess
import sys

CANDIDATE_PATHS = [
    "/data/data/com.kugou.android/files/mmkv/mggkey_multi_process",
    "/data/user/0/com.kugou.android/files/mmkv/mggkey_multi_process",
]
FALLBACK_FIND = (
    "find /data/data/*/files/mmkv /data/user/0/*/files/mmkv "
    "-maxdepth 1 -iname 'mggkey*' 2>/dev/null | head -5"
)


def run(cmd):
    return subprocess.run(cmd, shell=True, capture_output=True)


def read_as_root(path):
    """用 su 读取文件内容到 bytes。"""
    r = run("su -c 'cat %s'" % path)
    if r.returncode == 0 and r.stdout:
        return r.stdout
    # 尝试普通读取（当前用户可读时）
    try:
        with open(path, "rb") as f:
            return f.read()
    except OSError:
        return None


def find_mmkv():
    for p in CANDIDATE_PATHS:
        r = run("su -c 'test -f %s && echo yes'" % p)
        if b"yes" in r.stdout:
            return p
    r = run("su -c \"%s\"" % FALLBACK_FIND)
    for line in r.stdout.decode(errors="ignore").splitlines():
        line = line.strip()
        if line:
            return line
    return None


def rv(b, i):
    """读 MMKV varint。"""
    r = 0
    s = 0
    while True:
        c = b[i]
        i += 1
        r |= (c & 0x7F) << s
        if not (c & 0x80):
            break
        s += 7
    return r, i


def parse_mmkv(data):
    """解析 MMKV 键值 -> {hash: ekey}"""
    out = {}
    i = 8  # 跳过 MMKV 头部
    n = len(data)
    while i < n - 4:
        try:
            klen, i = rv(data, i)
            if klen <= 0 or klen > 64:
                break
            key = data[i:i + klen]
            i += klen
            blen, i = rv(data, i)
            if blen <= 0 or i + blen > n:
                break
            blob = data[i:i + blen]
            i += blen
            slen, j = rv(blob, 0)
            val = blob[j:j + slen]
            out[key.decode("latin1")] = val.decode("latin1")
        except Exception:
            break
    return out


def main():
    out_path = sys.argv[1] if len(sys.argv) > 1 else os.path.expanduser("~/.kugou_skill/kgg.key")
    src = find_mmkv()
    if not src:
        print("找不到酷狗 MMKV 密钥库 (mggkey_multi_process)。", file=sys.stderr)
        print("需要: 1) 手机已装酷狗客户端且下载过歌曲; 2) 有 root (su)。", file=sys.stderr)
        sys.exit(1)
    print("密钥库:", src)
    data = read_as_root(src)
    if not data:
        print("读取密钥库失败（需要 root / su 授权）", file=sys.stderr)
        sys.exit(1)
    print("大小: %d 字节" % len(data))

    pairs = parse_mmkv(data)
    good = {
        k: v for k, v in pairs.items()
        if re.fullmatch(r"[0-9a-f]{32}", k) and re.fullmatch(r"[A-Za-z0-9+/=]+", v)
    }
    os.makedirs(os.path.dirname(out_path), exist_ok=True)
    with open(out_path, "w") as f:
        for k, v in good.items():
            f.write(k + "$" + v + "\n")
    print("提取密钥 %d 条 -> %s" % (len(good), out_path))


if __name__ == "__main__":
    main()
