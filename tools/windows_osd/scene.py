"""Restricted, display-only overlay XML shared by Desktop and F9."""

import re
import unicodedata
import xml.etree.ElementTree as ET


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def normalized(values, size):
    return len(values) == size and all(
        type(n) is int and 0 <= n <= 1000 for n in values
    )


COORDS = ("x1", "y1", "x2", "y2")


def safe_text(value, limit):
    return (
        isinstance(value, str)
        and bool(value.strip())
        and len(value) <= limit
        and all(
            unicodedata.category(ch) not in {"Cc", "Cf", "Cs", "Zl", "Zp"}
            for ch in value
        )
    )


def coordinates(node, keys):
    require(
        set(node.attrib) == set(keys)
        and all(re.fullmatch("[0-9]{1,4}", node.get(k)) for k in keys),
        "invalid_coordinates",
    )
    values = [int(node.get(k)) for k in keys]
    require(normalized(values, len(keys)), "invalid_coordinates")
    return values


def parse_xml(xml):
    require(
        isinstance(xml, str)
        and len(xml.encode()) <= 4096
        and "<!" not in xml
        and "<?" not in xml
        and not re.search(r"\sxmlns(?:[:=]|\s)", xml),
        "invalid_xml",
    )
    root = ET.fromstring(xml)
    require(
        root.tag == "overlay" and not (root.text or "").strip() and 1 <= len(root) <= 4,
        "invalid_scene",
    )
    pos = coordinates(root, ("x", "y")) if root.attrib else [12, 82]
    summary = ""
    tags = []
    for i, node in enumerate(root):
        require(len(node) == 0 and not (node.tail or "").strip(), "nested_content")
        if i == 0 and node.tag == "text":
            summary = node.text
            require(
                node.tag == "text" and not node.attrib and safe_text(node.text, 180),
                "invalid_summary",
            )
        else:
            require(
                node.tag in ("tag", "arrow") and safe_text(node.text, 16), "invalid_tag"
            )
            box = coordinates(node, COORDS)
            w, h = box[2] - box[0], box[3] - box[1]
            t = {"label": node.text, "box": box}
            if node.tag == "arrow":
                require(w * w + h * h >= 400, "short_arrow")
                t["arrow"] = True
            else:
                require(w >= 6 and h >= 6 and w * h <= 300000, "invalid_box")
            tags.append(t)
            require(len(tags) <= 3, "too_many_marks")
    return {"position": pos, "summary": summary, "tags": tags}


def serialize(layout):
    x, y = layout["position"]
    scene = ET.Element("overlay", x=str(x), y=str(y))
    if layout["summary"]:
        ET.SubElement(scene, "text").text = layout["summary"]
    for t in layout["tags"]:
        ET.SubElement(
            scene,
            "arrow" if t.get("arrow") else "tag",
            dict(zip(COORDS, map(str, t["box"]))),
        ).text = t["label"]
    data = ET.tostring(scene, encoding="utf-8")
    require(parse_xml(data.decode()) == layout, "xml_round_trip")
    return data
