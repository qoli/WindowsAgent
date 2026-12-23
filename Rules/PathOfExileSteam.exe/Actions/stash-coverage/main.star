def main(ctx):
    a = ctx.inputs
    n, i, w, h = a["size"], a["index"]-1, a["width"], a["height"]
    mask = a["mask"]
    if len(mask) != n*n or i >= len(mask):
        fail("COVERAGE_BOUNDS")
    if (i%n+w > n or i//n+h > n or (i%n and mask[i-1] in "OU") or
        (i >= n and mask[i-n] in "OU")):
        return dict(result="MEASURE")
    indices = [i+y*n+x+1 for y in range(h) for x in range(w)]
    if any([mask[j-1] not in "OU" for j in indices]):
        return dict(result="MEASURE")
    for j in range(i+1, len(mask)):
        if mask[j] in "OU" and j+1 not in indices:
            return dict(result="CLAIM", indices=indices, nextIndex=j+1)
    return dict(result="CLAIM", indices=indices, nextIndex=0)
