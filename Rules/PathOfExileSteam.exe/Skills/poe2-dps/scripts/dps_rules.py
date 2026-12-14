"""Numerical rules for individual bow hits. Percentages start at effective level 1."""

# See references/contract.md for the source tables and patch boundaries.
VERSION = "1.0.0"
POB_REVISION = "3d6df1a6600976d50131baa5698e606f31e51db5"
TYPES = ("Physical", "Cold", "Fire", "Lightning", "Chaos")
ELEMENTS = ("Cold", "Fire", "Lightning")

# fmt: off
ICE_SHOT = (
    95, 105, 115, 126, 136, 147, 158, 168, 178, 188,
    199, 210, 223, 237, 251, 267, 284, 303, 323, 344,
    367, 391, 418, 445, 475, 507, 540, 576, 615, 656,
    699, 746, 796, 849, 905, 966, 1030, 1099, 1172, 1250,
)
BOW_HIT = (
    100, 110, 121, 132, 142, 153, 164, 174, 182, 191,
    201, 211, 222, 233, 244, 257, 269, 283, 297, 312,
    327, 344, 361, 379, 398, 418, 439, 461, 484, 508,
    533, 560, 588, 618, 648, 681, 715, 751, 788, 828,
)
SNIPE_EXPLOSION = (
    400, 440, 484, 529, 573, 618, 664, 708, 748, 790,
    837, 886, 939, 997, 1059, 1125, 1197, 1275, 1358, 1449,
    1545, 1648, 1758, 1875, 2000, 2133, 2275, 2427, 2589, 2761,
    2945, 3141, 3351, 3574, 3812, 4066, 4337, 4626, 4934, 5262,
)
ICY_BLAST = (
    480, 528, 582, 638, 695, 755, 818, 881, 942, 1010,
    1086, 1170, 1265, 1370, 1488, 1620, 1769, 1936, 2124, 2337,
    2570, 2827, 3110, 3421, 3763, 4140, 4554, 5009, 5510, 6061,
    6667, 7334, 8068, 8875, 9762, 10738, 11812, 12994, 14293, 15722,
)
HERALD_EXPLOSION = (
    70, 77, 85, 93, 102, 110, 119, 127, 135, 144,
    153, 163, 174, 186, 199, 214, 229, 247, 265, 286,
    308, 332, 357, 385, 415, 447, 481, 518, 559, 602,
    648, 698, 752, 810, 873, 941, 1013, 1092, 1176, 1267,
)
# fmt: on

# Attack damage per level, physical-to-cold %, area hit, automatic rate %.
# Channelling and triggered hits need a separately supplied event rate.
PARTS = {
    ("Ice Shot", "Arrow"): (ICE_SHOT, 80, False, 90),
    ("Ice Shot", "Shards"): (ICE_SHOT, 100, False, None),
    ("Bow Shot", "Bow Shot"): (BOW_HIT, 0, False, 100),
    ("Snipe", "Arrow"): (BOW_HIT, 0, False, None),
    ("Snipe", "Explosion"): (SNIPE_EXPLOSION, 0, True, None),
    ("Snipe", "Icy Blast"): (ICY_BLAST, 100, True, None),
    ("Herald of Ice", "Explosion"): (HERALD_EXPLOSION, 100, True, None),
}
RAPID = {"Rapid Attacks I": 15, "Rapid Attacks II": 20}
ARMAMENT = {"Elemental Armament I": 20, "Elemental Armament II": 25}
TEMPORARY = {
    "Ice Bite I": ("Cold", 25),
    "Ice Bite II": ("Cold", 30),
    "Innervate": ("Lightning", 25),
}
# Frozen Spite and Chain are separate hits. Increased area changes coverage.
SUPPORTS = (
    set(RAPID)
    | set(ARMAMENT)
    | set(TEMPORARY)
    | {
        "Concentrated Area",
        "Elemental Focus",
        "Frozen Spite",
        "Magnified Area I",
        "Magnified Area II",
        "Chain I",
    }
)
