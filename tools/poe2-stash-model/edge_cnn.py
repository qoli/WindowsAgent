"""Leave-one-tab-out evaluation of local cell links and rectangle decoding."""
import argparse
import hashlib
import json
from pathlib import Path

import numpy as np
from PIL import Image
import torch
from torch import nn

import replay
from stash_data import occupied, owners


def load(folder):
    pages = []
    seen = set()
    for row in json.loads((folder / "index.json").read_bytes()):
        key, size = row["pixels"], row["size"]
        image = Image.open(folder / (key + ".png")).convert("RGB")
        if key in seen or hashlib.sha256(image.tobytes()).hexdigest() != key:
            raise ValueError("Duplicate or altered grid")
        seen.add(key)
        truth = set(map(tuple, row["reference"]))
        labels = owners(truth, size).ravel()
        active = set(map(int, np.flatnonzero(occupied(image, size))))
        edges, patches = [], []
        # Rotate both link directions to a vertical seam. Keep the seam centred.
        p = 840 // size
        for i in sorted(active):
            x, y = i % size * p, i // size * p
            for j in (i + 1, i + size):
                if j not in active or (j == i + 1 and x + p == 840):
                    continue
                if j == i + 1:
                    patch = image.crop((x + p - p//4, y, x + p + p//4, y + p))
                else:
                    patch = image.crop((x, y + p - p//4, x + p, y + p + p//4))
                    patch = patch.transpose(Image.Transpose.ROTATE_90)
                edges.append((i, j))
                patches.append(np.asarray(patch.resize((16, 32), Image.Resampling.BILINEAR)))
        features = torch.from_numpy(np.asarray(patches).reshape(-1, 32, 16, 3)).permute(0, 3, 1, 2)
        targets = torch.tensor([labels[i] == labels[j] for i, j in edges], dtype=torch.float32)
        pages.append(dict(group=row["group"], size=size, truth=truth, active=active,
                          saved=set(map(tuple, row["saved"])), edges=edges,
                          x=features.float() / 128 - 0.5, y=targets))
    return pages


def network():
    return nn.Sequential(nn.Conv2d(3, 12, 3, padding=1), nn.ReLU(), nn.MaxPool2d(2),
                         nn.Conv2d(12, 16, 3, padding=1), nn.ReLU(), nn.MaxPool2d(2),
                         nn.Conv2d(16, 24, 3, padding=1), nn.ReLU(),
                         nn.AdaptiveAvgPool2d((1, 4)), nn.Flatten(), nn.Linear(96, 1))


def fit(pages, seed, epochs):
    torch.manual_seed(seed)
    model = network()
    opt = torch.optim.AdamW(model.parameters(), lr=.003)
    x = torch.cat([p["x"] for p in pages])
    y = torch.cat([p["y"] for p in pages])
    for _ in range(epochs):
        for idx in torch.randperm(len(y)).split(128):
            batch = x[idx]
            if torch.rand(()) < .5:
                batch = batch.flip(2)
            if torch.rand(()) < .5:
                batch = batch.flip(3)
            loss = nn.functional.binary_cross_entropy_with_logits(model(batch).flatten(), y[idx])
            opt.zero_grad()
            loss.backward()
            opt.step()
    return model.eval()


def components(active, scores, size):
    # Unconstrained link prediction. Nonrectangular components stay unresolved.
    links = {i: set() for i in active}
    for (i, j), logit in scores.items():
        if logit > 0:
            links[i].add(j)
            links[j].add(i)
    remaining, result = set(active), set()
    while remaining:
        group = {remaining.pop()}
        pending = list(group)
        while pending:
            new = links[pending.pop()] & remaining
            remaining -= new
            group.update(new)
            pending.extend(new)
        w = len({i % size for i in group})
        h = len({i // size for i in group})
        if len(group) == w*h and w <= 2 and h <= 4:
            result.add((min(group), w, h))
    return result


def choices(active, scores, size):
    # Every edge is charged once at its upper/left cell. Binary log loss
    # minus its minimum equals abs(logit) for a disagreement, zero otherwise.
    options = {}
    for i in sorted(active):
        options[i] = []
        for w in (1, 2):
            for h in range(1, 5):
                if i % size + w > size or i // size + h > size:
                    continue
                region = set(replay.cells(i, w, h, size))
                if not region <= active:
                    continue
                cost = 0
                for a in region:
                    for b in (a+1, a+size):
                        value = scores.get((a, b), 0)
                        if (b in region) != (value > 0):
                            cost += abs(value)
                options[i].append((sum(1 << j for j in region), cost, (i, w, h)))
    return options


def evaluate(pages, seed, epochs, predictions=None):
    report = {}
    groups = sorted({p["group"] for p in pages})
    if len(groups) < 2:
        raise ValueError("Need at least two independent tab groups")
    for g in groups:
        training = [p for p in pages if p["group"] != g]
        model = fit(training, seed, epochs)
        for n, page in enumerate(pages):
            if page["group"] != g:
                continue
            with torch.no_grad():
                logits = model(page["x"]).flatten().tolist()
            scores = dict(zip(page["edges"], [round(v*1000) for v in logits]))
            args = page["active"], scores, page["size"]
            options = choices(*args)
            methods = dict(saved_knn=page["saved"], cnn=components(*args),
                           greedy=replay.solve(options, 1), beam64=replay.solve(options, 64))
            if predictions is not None:
                predictions[n] = {k: sorted(v) for k, v in methods.items()}
            report[f"{g}/{n}"] = {k: replay.measure(page["truth"], v) for k, v in methods.items()}
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("--seed", type=int, default=42)
    parser.add_argument("--epochs", type=int, default=16)
    parser.add_argument("--predictions", type=Path, help="new private JSON file for rectangle review")
    args = parser.parse_args()
    if args.epochs < 1:
        parser.error("epochs must be positive")
    if args.predictions and args.predictions.resolve().is_relative_to(Path(__file__).resolve().parents[2]):
        parser.error("keep predictions outside the checkout")
    torch.set_num_threads(3)
    pages = load(args.folder)
    predictions = {}
    report = evaluate(pages, args.seed, args.epochs, predictions)
    if args.predictions:
        with args.predictions.open("x") as output:
            json.dump(predictions, output)
    print(json.dumps(dict(seed=args.seed, epochs=args.epochs,
                          parameters=sum(p.numel() for p in network().parameters()),
                          edges=sum(len(p["edges"]) for p in pages),
                          totals=replay.summarize(report), pages=report), indent=2))
