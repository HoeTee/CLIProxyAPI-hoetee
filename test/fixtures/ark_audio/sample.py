from math import pi, sin
from pathlib import Path
from struct import pack
from sys import argv
import wave

output = Path(argv[1]) if len(argv) > 1 else Path(__file__).with_name("sample.wav")
with wave.open(str(output), "wb") as sample:
    sample.setparams((1, 2, 16_000, 0, "NONE", "not compressed"))
    sample.writeframes(b"".join(pack("<h", round(4096 * sin(2 * pi * 440 * i / 16_000)))
                                for i in range(1600)))
