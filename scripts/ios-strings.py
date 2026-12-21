#!/usr/bin/env python3
"""Writes the iPhone app's Localizable.strings from Android's strings.xml, so
every text has one copy and both apps say the same in the same languages."""
import pathlib
import re
import xml.etree.ElementTree as ET

root = pathlib.Path(__file__).resolve().parent.parent
for xml in sorted((root / "android/app/src/main/res").glob("values*/strings.xml")):
    lang = xml.parent.name.removeprefix("values").lstrip("-") or "en"
    lines = []
    for s in ET.parse(xml).getroot().iter("string"):
        v = (s.text or "").replace("\\'", "'").replace('\\"', '"')
        assert "\\" not in v, f"{xml}: {s.get('name')} has an escape this script does not convert"
        v = re.sub(r"%(\d+\$)?s", r"%\1@", v)  # Foundation's formats: %@ for text,
        v = re.sub(r"%(\d+\$)?d", r"%\1lld", v)  # %lld for Swift's 64-bit integers
        lines.append('"%s" = "%s";\n' % (s.get("name"), v.replace('"', '\\"')))
    out = root / "ios/CanalPeer" / f"{lang}.lproj" / "Localizable.strings"
    out.parent.mkdir(exist_ok=True)
    out.write_text("".join(lines), encoding="utf-8")
