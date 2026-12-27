#include "macro_engine.h"
#include "controls.h"

#include <algorithm>
#include <cmath>

namespace navshift {
namespace {
using Op = MacroStep::Op;
using Repeat = MacroProgram::Repeat;
using Kind = Binding::Kind;

std::uint32_t Buttons(const ControllerState& pad, const GameMapping* mapping) {
    auto result = pad.buttons;
    auto directions = [&](int start, float x, float y) {
        if (x < -.4F)
            result |= game_bits[start];
        if (x > .4F)
            result |= game_bits[start + 1];
        if (y < -.4F)
            result |= game_bits[start + 2];
        if (y > .4F)
            result |= game_bits[start + 3];
    };
    if (!mapping || mapping->right_stick == StickRoute::pan)
        directions(pan_index, pad.right_x, pad.right_y);
    if (mapping && mapping->left_stick == StickRoute::wasd)
        directions(move_index, pad.left_x, pad.left_y);
    return result;
}

int Axis(float value) {
    return static_cast<int>(std::lround(value * (value < 0 ? 32768.F : 32767.F)));
}

void AddKey(Actions& out, int key, bool coh3) {
    if (coh3 && key == control)
        key = game_control;
    if (key && std::find(out.held.begin(), out.held.end(), key) == out.held.end())
        out.held.push_back(key);
}

void Merge(Actions& out, const Outputs& held, bool coh3, std::uint8_t pressure = 0) {
    for (int key : held.keys)
        AddKey(out, key, coh3);
    if (pressure && (held.buttons & (lt | rt))) {
        if (held.buttons & lt)
            out.pad.left_trigger = std::max(out.pad.left_trigger, pressure);
        if (held.buttons & rt)
            out.pad.right_trigger = std::max(out.pad.right_trigger, pressure);
        out.pad.buttons |= held.buttons & ~(lt | rt);
    } else {
        out.pad.buttons |= held.buttons;
    }
}

void Change(Outputs& held, const Outputs& keys, bool down) {
    if (down) {
        held.buttons |= keys.buttons;
        held.keys.insert(held.keys.end(), keys.keys.begin(), keys.keys.end());
    } else {
        held.buttons &= ~keys.buttons;
        for (int key : keys.keys)
            std::erase(held.keys, key);
    }
}
} // namespace

void MacroEngine::Clear() {
    sources_ = {};
    runs_ = {};
    cycle_positions_.clear();
    previous_ = 0;
    layer_ = 0;
}

void MacroEngine::Reset() {
    Clear();
    mapping_.reset();
    cancelled_ = false;
}

void MacroEngine::Suspend(const GameProfile& profile, const ControllerState& pad) {
    Clear();
    mapping_ = profile.mapping;
    // Leaving a game adapter can itself be the neutral sample. In that
    // case the very next targeting press must go through immediately.
    cancelled_ = mapping_ && Buttons(pad, mapping_.get()) != 0;
}

std::string MacroEngine::Status() const {
    if (!mapping_)
        return {};
    std::string text;
    if (layer_)
        text = mapping_->layers[layer_].name;
    for (std::size_t i = 0; i < runs_.size(); ++i) {
        const auto* binding = runs_[i].binding;
        if (!binding || binding->kind == Kind::hold)
            continue;
        if (!text.empty())
            text += "   /   ";
        text += game_buttons[i];
        text += " ";
        text += binding->label;
    }
    return text;
}

const Trigger* MacroEngine::Find(int button, std::uint32_t buttons, int& prefix) const {
    // Resolve once on the rising edge. Releasing the prefix first must never
    // start the same button's base binding.
    for (auto index : {layer_, std::size_t{0}}) {
        const auto& table = mapping_->layers[index].triggers;
        const Trigger* fallback = nullptr;
        for (const auto& [pair, trigger] : table) {
            if (pair.second != button)
                continue;
            if (pair.first == no_button) {
                fallback = &trigger;
            } else if (buttons & game_bits[pair.first]) {
                prefix = pair.first;
                return &trigger;
            }
        }
        if (fallback || !index)
            return fallback;
    }
    return nullptr;
}

void MacroEngine::Start(int button, const Binding& binding, bool down, std::uint64_t now) {
    if (binding.kind == Kind::none || binding.kind == Kind::layer)
        return;
    if (binding.kind == Kind::cycle) {
        const auto& choices = mapping_->cycles[binding.index];
        auto& next = cycle_positions_[binding.index];
        Start(button, choices[next], down, now);
        next = (next + 1) % choices.size();
        return;
    }
    if (binding.kind == Kind::cancel) {
        cancelled_ = true;
        return;
    }
    auto& run = runs_[button];
    const auto repeat =
        binding.kind == Kind::macro ? mapping_->programs[binding.index].repeat : Repeat::finite;
    const bool toggle = binding.kind == Kind::toggle || repeat == Repeat::toggle;
    if (toggle && run.binding == &binding) {
        run = {};
        return;
    }
    if (binding.kind == Kind::hold && down) {
        sources_[button].held = binding.outputs;
        return;
    }
    // Retriggering replaces this source's sequence. Leave one release frame
    // between two pulses of the same button, even when the game polls slowly.
    const bool releasing = !run.held.empty() || run.axes != PadOutput{};
    run = {};
    run.binding = &binding;
    run.due = now + (releasing ? 1 : 0);
    run.until_release = repeat == Repeat::held;
}

void MacroEngine::Resolve(int button, std::uint32_t buttons, std::uint64_t now) {
    auto& source = sources_[button];
    const auto bit = game_bits[button];
    const bool down = (buttons & bit) != 0;
    if (source.pending && now > source.deadline) {
        Start(button, source.trigger->Get(Gesture::tap), false, now);
        source = {};
    }
    if (down && !(previous_ & bit)) {
        int prefix = no_button;
        const auto* trigger = Find(button, buttons, prefix);
        const bool twice = source.pending && source.trigger == trigger;
        source = {};
        source.down = true;
        source.trigger = trigger;
        source.prefix = prefix;
        source.since = now;
        if (trigger) {
            source.fired = twice;
            Start(button, trigger->Get(twice ? Gesture::double_press : Gesture::press), true, now);
        }
    }
    if (!source.down)
        return;
    const auto* trigger = source.trigger;
    // Releasing both in a single sample still qualifies as a chord tap.
    if (down && source.prefix != no_button && !(buttons & game_bits[source.prefix])) {
        if (runs_[button].until_release)
            runs_[button] = {};
        source = {};
        return;
    }
    if (trigger && !source.fired && trigger->Has(Gesture::long_press) &&
        now - source.since >= mapping_->long_ms) {
        source.fired = true;
        Start(button, trigger->Get(Gesture::long_press), down, now);
    }
    if (down)
        return;
    if (runs_[button].until_release)
        runs_[button] = {};
    source.held = {};
    source.down = false;
    if (trigger && !source.fired && trigger->Timed()) {
        if (trigger->Has(Gesture::double_press)) {
            source.pending = true;
            source.deadline = now + mapping_->double_ms;
            return;
        }
        Start(button, trigger->Get(Gesture::tap), false, now);
    }
    if (trigger)
        Start(button, trigger->Get(Gesture::release), false, now);
    source = {};
}

void MacroEngine::Advance(Run& run, std::uint64_t now, Actions& out) {
    if (!run.binding || now < run.due)
        return;
    if (run.binding->kind != Kind::macro) {
        if (!run.executing) {
            run.held = run.binding->outputs;
            run.executing = true;
            run.due = now + mapping_->pulse_ms;
        } else if (run.binding->kind != Kind::toggle) {
            run = {};
        }
        return;
    }

    const auto& program = mapping_->programs[run.binding->index];
    bool released = false;
    if (run.executing) {
        const auto& last = program.steps[run.step++];
        if (last.op == Op::pulse) {
            Change(run.held, last.outputs, false);
            released = true;
        } else if (last.op == Op::left_stick || last.op == Op::right_stick || last.op == Op::trigger) {
            run.axes = {};
            released = true;
        }
        run.executing = false;
    }
    if (run.step == program.steps.size()) {
        if (program.repeat == Repeat::finite && ++run.iteration == program.count) {
            run = {};
        } else {
            run.step = 0;
            run.due = now + program.interval;
        }
        return;
    }
    const auto& step = program.steps[run.step];
    // Never catch up by collapsing a down/up pair into one snapshot. A wait
    // may start on a release frame, but another press must use a later poll.
    if (released && step.op != Op::wait)
        return;
    run.due = now + step.ms;
    run.executing = true;
    switch (step.op) {
    case Op::pulse:
    case Op::down:
    case Op::up:
        Change(run.held, step.outputs, step.op != Op::up);
        break;
    case Op::wait:
        break;
    case Op::move:
        out.dx += step.x;
        out.dy += step.y;
        break;
    case Op::wheel:
        out.wheel += step.y;
        break;
    case Op::trigger:
        (step.outputs.buttons == lt ? run.axes.left_trigger : run.axes.right_trigger) =
            static_cast<std::uint8_t>(step.x);
        break;
    case Op::left_stick:
        run.axes.lx = step.x;
        run.axes.ly = step.y;
        break;
    case Op::right_stick:
        run.axes.rx = step.x;
        run.axes.ry = step.y;
        break;
    }
}

void MacroEngine::Tick(const GameProfile& profile, ControllerState pad, std::uint64_t now, Actions& out,
                       bool win_down) {
    if (mapping_ != profile.mapping) {
        Reset();
        mapping_ = profile.mapping;
    }
    const auto buttons = Buttons(pad, mapping_.get());
    if (!mapping_) {
        for (std::size_t i = 0; i < profile.keys.size(); ++i)
            if (buttons & game_bits[i])
                AddKey(out, profile.keys[i], profile.coh3);
    } else {
        if (cancelled_) {
            cancelled_ = buttons != 0;
            return;
        }
        if (mapping_->left_stick == StickRoute::pad) {
            out.pad.lx = Axis(pad.left_x);
            out.pad.ly = Axis(-pad.left_y);
        }
        if (mapping_->right_stick == StickRoute::pad) {
            out.pad.rx = Axis(pad.right_x);
            out.pad.ry = Axis(-pad.right_y);
        }
        layer_ = 0;
        for (const auto& [pair, trigger] : mapping_->layers[0].triggers) {
            const auto& binding = trigger.Get(Gesture::press);
            if (binding.kind == Kind::layer && (buttons & game_bits[pair.second])) {
                layer_ = binding.index;
                break;
            }
        }
        if (cycle_positions_.size() != mapping_->cycles.size())
            cycle_positions_.resize(mapping_->cycles.size());
        for (std::size_t i = 0; i < sources_.size(); ++i) {
            if (!(mapping_->prefixes & game_bits[i]))
                Resolve(static_cast<int>(i), buttons, now);
        }
        previous_ = buttons;
        if (cancelled_) {
            Suspend(profile, pad);
            out.pad = {};
            return;
        }
        for (std::size_t i = 0; i < runs_.size(); ++i) {
            auto& source = sources_[i];
            auto& run = runs_[i];
            // Cancel the whole sequence, including waits, pending tap and
            // mouse-only tails. The outer guard still protects direct keys.
            if (win_down) {
                // Do not reduce a protected combination such as Ctrl + Mouse.Left
                // to an unintended bare click. Preserve unrelated mouse holds.
                const bool keyboard = std::any_of(source.held.keys.begin(), source.held.keys.end(),
                                                  [](int key) { return !IsMouseButton(key); });
                if (keyboard || run.binding || source.pending || (source.trigger && source.trigger->Timed()))
                    out.macro_blocked = true;
                run = {};
                if (keyboard ||
                    (source.trigger && (source.trigger->Timed() || source.trigger->Has(Gesture::release))))
                    source = {};
            }
            if (source.down && !source.trigger) {
                if (i < profile.keys.size())
                    AddKey(out, profile.keys[i], profile.coh3);
                if (i >= move_index)
                    AddKey(out, "ADWS"[i - move_index], false);
            }
            const std::uint8_t pressure = game_bits[i] == lt   ? pad.left_trigger
                                          : game_bits[i] == rt ? pad.right_trigger
                                                               : 0;
            Merge(out, source.held, profile.coh3, pressure);
            Advance(run, now, out);
            Merge(out, run.held, profile.coh3);
            if (!run.binding || run.binding->kind != Kind::macro || !run.executing)
                continue;
            const auto op = mapping_->programs[run.binding->index].steps[run.step].op;
            if (op == Op::trigger) {
                out.pad.left_trigger = std::max(out.pad.left_trigger, run.axes.left_trigger);
                out.pad.right_trigger = std::max(out.pad.right_trigger, run.axes.right_trigger);
            }
            if (op == Op::left_stick) {
                out.pad.lx = run.axes.lx;
                out.pad.ly = run.axes.ly;
            }
            if (op == Op::right_stick) {
                out.pad.rx = run.axes.rx;
                out.pad.ry = run.axes.ry;
            }
        }
        // Simultaneous opposite directions from independent owners are neutral.
        for (auto pair : {3U, 12U})
            if ((out.pad.buttons & pair) == pair)
                out.pad.buttons &= ~pair;
    }
    std::stable_partition(out.held.begin(), out.held.end(), IsModifier);
}
} // namespace navshift
