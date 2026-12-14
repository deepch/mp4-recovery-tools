#!/bin/sh
set -eu
cd "$(dirname "$0")"
ffmpeg -f lavfi -i testsrc=size=16x16:rate=10:duration=1 \
  -f lavfi -i sine=frequency=440:sample_rate=48000:duration=1 \
  -c:v libx264 -pix_fmt yuv420p -g 10 -c:a aac \
  -movflags +faststart -y minimal.mp4
