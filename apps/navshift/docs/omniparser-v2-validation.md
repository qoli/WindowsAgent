# OmniParser v2 capability validation

Validation date: 2026-09-15

## Outcome

Microsoft OmniParser v2 successfully parsed one fresh 3840x2160 Windows desktop
capture on an NVIDIA GeForce RTX 4070 Ti. The run produced a machine-readable
result and a labeled overlay without using the Navshift synthetic HUD boxes.

The input was a Steam CEF UI because Windows foreground activation did not move
the newly launched Edge window above Steam. This run validates screen parsing,
not browser interaction acceptance.

| Evidence | Result |
| --- | --- |
| Upstream source | `microsoft/OmniParser` tag `v.2.0.1`, commit `b0d5c9f5701f7e2be4771872e6e928da77759df3` |
| Model | `microsoft/OmniParser-v2.0` icon detector and Florence captioner |
| Input | 3840x2160 JPEG, SHA-256 `35b6fc7b54b640e70b06ff770a3681caaa4d882c17deae509db1d2e8fed0bd01` |
| Runtime | Python 3.12.11, Torch 2.12.1+cu130, Transformers 4.49.0, CUDA 13.0 |
| Detection | 80 raw icons; 63.2 ms YOLO inference |
| Parsed snapshot | 102 elements: 78 interactive icons and 24 text elements |
| Provenance | 24 OCR, 46 YOLO+OCR, 32 YOLO+Florence |
| Contract check | 0 invalid normalized `xyxy` rectangles |
| End-to-end parse | 3.926 seconds |
| Windows invocation | `act_8ecd6881f1f3d2a341beb03569820baa`, exit code 0 |

The raw capture, OCR content, JSON result, and overlay remain in the ignored
`.artifacts/` directory because they contain private desktop content. They are
not repository fixtures.

## Reproduction boundary

[`tools/omniparser_v2_validate.py`](../tools/omniparser_v2_validate.py) wraps a
single upstream `Omniparser.parse` call. It requires CUDA, validates every
returned element, and writes JSON plus an overlay. It does not start Gradio,
OmniTool, a VM, or an input-control agent.

The upstream requirements are not sufficiently pinned for a reproducible
Windows GPU environment. Installing them on 2026-09-15 selected CPU-only Torch
2.14.0 and Transformers 5.17.0. This validation therefore used the paired
PyTorch Windows CUDA wheels `torch==2.12.1` and `torchvision==0.27.1` from the
official CUDA 13.0 index, plus `transformers==4.49.0` to remain before the
known Florence remote-code generation break at Transformers 4.50.

The caption weights directory must be named `icon_caption_florence`, exactly as
the upstream README instructs. Upstream selects its Florence prompt branch by
testing whether the model path contains `florence`; retaining the Hugging Face
download name `icon_caption` instead reproduced an attention-mask mismatch.

EasyOCR is also constructed at module import time. The runner disables only its
progress-bar verbosity and uses Python UTF-8 mode so bounded WindowsAgent logs
are not exhausted by download output. Recognition providers and inference
parameters are unchanged.

## Adapter decision

OmniParser remains an external runtime. Navshift does not copy its code or model
weights into the C++ executable. Both the synthetic adapter and the OmniParser
parsed-content adapter emit a neutral `UiSnapshot`. Only elements marked
`interactivity=true` become boxed navigation candidates. Provider, capture ID,
source, normalized bounds, and labels stay explicit.

There is no alternate OCR, detector, UI Automation, or VLM fallback. A missing
runtime, invalid element, out-of-range rectangle, or CUDA failure is terminal.

## Upstream references

- [Microsoft OmniParser repository](https://github.com/microsoft/OmniParser)
- [OmniParser v2.0 model card](https://huggingface.co/microsoft/OmniParser-v2.0)
- [PyTorch Windows CUDA version matrix](https://pytorch.org/get-started/previous-versions/)
