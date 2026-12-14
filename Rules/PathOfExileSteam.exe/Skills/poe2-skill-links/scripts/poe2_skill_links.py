"""Interpret socket evidence independently of build preferences."""


def link(skills, main, support):
    hits = [x for x in skills if x["typeLine"] == main]
    if len(hits) != 1:
        return "skill-not-listed" if not hits else "ambiguous-skill"
    children = hits[0].get("socketedItems")
    if not isinstance(children, list):
        return "links-unknown"
    if any(c["typeLine"] == support and c.get("support") is True for c in children):
        return "linked"
    if any(c.get("support") is not True for c in children):
        return "links-unknown"
    sockets = hits[0].get("sockets")
    if not sockets or any(s.get("type") != "gem" for s in sockets):
        return "socket-evidence-needed"
    indices = [c.get("socket") for c in children]
    if any(type(i) is not int or not 0 <= i < len(sockets) for i in indices):
        return "socket-evidence-needed"
    if len(set(indices)) != len(children):
        return "socket-evidence-needed"
    return "not-linked" if len(children) < len(sockets) else "slots-filled"
