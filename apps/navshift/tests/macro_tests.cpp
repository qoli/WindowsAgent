#include "controls.h"
#include "hud_hints.h"

#include <fstream>
#include <iostream>
#include <sstream>

#define CHECK(...)                                                                                           \
    do {                                                                                                     \
        if (!(__VA_ARGS__)) {                                                                                \
            std::cerr << __LINE__ << " failed: " #__VA_ARGS__ "\n";                                          \
            return 1;                                                                                        \
        }                                                                                                    \
    } while (false)

using namespace navshift;
namespace {
struct Harness {
    Controls controls;
    std::uint64_t now = 0;
    std::wstring error;

    bool Load(const std::string& text) {
        std::istringstream input(text);
        GameProfile game;
        if (!ReadProfile(input, &game, &error)) {
            std::wcerr << error << L"\n";
            return false;
        }
        controls.SetMode(Mode::game);
        controls.game = std::move(game);
        Tick();
        return true;
    }

    Actions Tick(std::uint32_t buttons = 0, unsigned elapsed = 16, bool win = false, float lx = 0,
                 float ry = 0) {
        return controls.Tick({true, buttons, 0, ry, lx, 0}, now += elapsed, {10, 20}, {0, 0, 1920, 1080},
                             false, win);
    }
};

bool Empty(const Actions& out) {
    return out.held.empty() && !out.tap && !out.dx && !out.dy && !out.wheel && out.pad == PadOutput{};
}
} // namespace

int main() {
    constexpr auto a = controller_a, b = controller_b, x = controller_x, y = controller_y;
    constexpr auto up = controller_dpad_up;
    Harness h;
    auto& c = h.controls;
    GamePreview preview;
    CHECK(preview.Text() == L"PREVIEW" && !preview.Update({}, 10));
    Actions sample;
    sample.held = {shift, mouse_left};
    CHECK(preview.Update(sample, 20) && !preview.Update(sample, 60));
    CHECK(!preview.Update({}, 80));
    CHECK(preview.Update(sample, 100));
    sample = {};
    sample.pad.buttons = controller_a;
    CHECK(preview.Update(sample, 110));
    CHECK(preview.Text() == L"PREVIEW    Shift + Mouse.Left   →   Shift + Mouse.Left   →   Pad.A");
    sample.pad.buttons = controller_b;
    CHECK(preview.Update(sample, 200) && preview.Text().ends_with(L"Pad.A   →   Pad.B"));
    CHECK(!preview.Update({}, 1999) && preview.Update({}, 2000) && preview.Text() == L"PREVIEW");
    CHECK(KeyName(112) == "F1" && KeyName(game_control) == "Ctrl" && KeyName(mouse_x1) == "Mouse.X1");
    CHECK(h.Load("\xef\xbb\xbfSpeed = 200\r\n[Gamepad]\nY = Macro.Attack\nX = Macro(Other)\n"
                 "[Macro.Attack]\nSteps = Key(A,32), Wait(80), Click(Left,32)\n"
                 "[Macro.Other]\nSteps = Down(Shift), Call(Hit), Up(Shift)\n"
                 "[Macro.Hit]\nSteps = Key(Q, 48)\n"));
    CHECK(c.game.speed == 200 && !c.game.UsesPad());
    CHECK(h.Tick(y).held == std::vector<int>{'A'});
    CHECK(c.MacroStatus() == "Y Attack");
    CHECK(h.Tick(x, 16).held == std::vector<int>{shift, 'A'});
    CHECK(h.Tick(0, 16).held == std::vector<int>{shift, 'Q'});
    CHECK(h.Tick(0, 47).held == std::vector<int>{shift, 'Q'});
    CHECK(h.Tick(0, 1).held == std::vector<int>{shift});
    CHECK(Empty(h.Tick(0, 16)));
    CHECK(Empty(h.Tick(0, 15)));
    CHECK(h.Tick(0, 1).held == std::vector<int>{mouse_left});
    CHECK(Empty(h.Tick(0, 32)) && c.MacroStatus().empty());

    // A hitch may extend a press. It may not silently eat the second pulse.
    CHECK(h.Load("Y=Macro.Focus\n[Macro.Focus]\nSteps=Tap(1,1),Tap(1,1)"));
    CHECK(h.Tick(y).held == std::vector<int>{'1'});
    CHECK(Empty(h.Tick(y, 1000)));
    CHECK(h.Tick(y).held == std::vector<int>{'1'});
    CHECK(Empty(h.Tick(y)));
    CHECK(Empty(h.Tick(y, 1000)));
    h.Tick();
    CHECK(h.Tick(y).held == std::vector<int>{'1'});
    CHECK(Empty(h.Tick()));
    CHECK(h.Tick(y).held == std::vector<int>{'1'});
    h.Tick();
    h.Tick();
    h.Tick();
    CHECK(h.Load("Y=Macro.Focus\n[Macro.Focus]\nSteps=Key(1,100)"));
    CHECK(h.Tick(y).held == std::vector<int>{'1'});
    h.Tick();
    CHECK(Empty(h.Tick(y))); // replace, send a real up before restarting
    CHECK(h.Tick().held == std::vector<int>{'1'});

    CHECK(h.Load("PulseMs=30\nLongPressMs=300\nDoublePressMs=200\n[Gamepad]\n"
                 "DPadUp.Tap=1\nUp.Long=Ctrl+1\nUp.Double=Macro.Focus\n"
                 "[Macro.Focus]\nSteps=Tap(2,32), Wait(70), Tap(2,32)"));
    CHECK(Empty(h.Tick(up)));
    CHECK(Empty(h.Tick(up, 299)));
    CHECK(h.Tick(up, 1).held == std::vector<int>{control, '1'});
    CHECK(Empty(h.Tick()) && Empty(h.Tick(0, 1000)));
    CHECK(Empty(h.Tick(up)) && Empty(h.Tick()));
    CHECK(Empty(h.Tick(0, 200)));
    CHECK(h.Tick(0, 1).held == std::vector<int>{'1'});
    CHECK(Empty(h.Tick(0, 30)));
    h.Tick(up);
    h.Tick();
    CHECK(h.Tick(up, 200).held == std::vector<int>{'2'});
    CHECK(Empty(h.Tick(up, 32)));
    CHECK(h.Tick(up, 70).held == std::vector<int>{'2'});
    CHECK(Empty(h.Tick(up, 300)));
    CHECK(Empty(h.Tick()) && Empty(h.Tick(0, 250)));

    CHECK(h.Load("[Bindings]\nGamepad.RB+Y=Shift+Mouse.Left\nY=Q\nB.Release=1"));
    CHECK(Empty(h.Tick(rb)));
    CHECK(h.Tick(rb | y).held == std::vector<int>{shift, mouse_left});
    CHECK(Empty(h.Tick(y)) && Empty(h.Tick()));
    CHECK(h.Tick(y).held == std::vector<int>{'Q'});
    CHECK(h.Tick(rb | y).held == std::vector<int>{'Q'}); // pressing prefix late
    h.Tick();
    CHECK(Empty(h.Tick(b)));
    CHECK(h.Tick().held == std::vector<int>{'1'});
    CHECK(Empty(h.Tick(0, 48)));
    CHECK(h.Load("RB+Y.Tap=Ctrl+Q\nRB+A.Release=Mouse.Middle"));
    CHECK(Empty(h.Tick(rb | y)));
    CHECK(h.Tick().held == std::vector<int>{control, 'Q'});
    CHECK(Empty(h.Tick(0, 48)));
    CHECK(Empty(h.Tick(rb | a)) && h.Tick().held == std::vector<int>{mouse_middle});
    CHECK(Empty(h.Tick(0, 48)));
    CHECK(Empty(h.Tick(rb | y)) && Empty(h.Tick(y)) && Empty(h.Tick()));
    CHECK(h.Load("RB+LB=Keyboard.G"));
    CHECK(h.Tick(rb | lb).held == std::vector<int>{'G'});
    CHECK(h.Tick(rb | lb, 400).held == std::vector<int>{'G'} && !c.precision);
    CHECK(Empty(h.Tick()));

    CHECK(h.Load("RB=HoldLayer(Skills)\n[Layer.Skills]\nA=Keyboard.F1\nY=Macro.Combo\n"
                 "[Macro.Combo]\nSteps=Move(15,-20), Wheel(-2), Click(X2,25)"));
    CHECK(h.Tick(rb | a).held == std::vector<int>{112});
    CHECK(c.ActiveLayer() == 1 && c.MacroStatus() == "Skills");
    CHECK(h.Tick(a).held == std::vector<int>{112}); // resolve on press, never spill into a click
    CHECK(c.ActiveLayer() == 0);
    h.Tick();
    CHECK(h.Tick(a).held == std::vector<int>{mouse_left});
    CHECK(h.Tick(rb | b).held == std::vector<int>{mouse_right}); // inherited
    auto moved = h.Tick(rb | y);
    CHECK(moved.dx == 15 && moved.dy == -20 && !moved.wheel);
    CHECK(h.Tick().wheel == -2);
    CHECK(h.Tick().held == std::vector<int>{mouse_x2});
    CHECK(Empty(h.Tick(0, 25)));

    CHECK(h.Load("Y=Macro.Fast\nX=Toggle(Shift)\nA=Cancel\n"
                 "[Macro.Fast]\nSteps=Tap(Shift+Q,20)\nRepeat=WhileHeld\nInterval=30"));
    CHECK(h.Tick(x).held == std::vector<int>{shift});
    CHECK(h.Tick(y).held == std::vector<int>{shift, 'Q'});
    CHECK(h.Tick(y, 20).held == std::vector<int>{shift});
    CHECK(h.Tick(y, 29).held == std::vector<int>{shift});
    CHECK(h.Tick(y, 1).held == std::vector<int>{shift, 'Q'});
    CHECK(h.Tick().held == std::vector<int>{shift}); // cancel just Y
    CHECK(Empty(h.Tick(x)));
    h.Tick();
    h.Tick(y | x);
    CHECK(Empty(h.Tick(a | y)) && c.MacroStatus().empty());
    CHECK(Empty(h.Tick(y, 100)));
    CHECK(Empty(h.Tick()));
    CHECK(h.Tick(y).held == std::vector<int>{shift, 'Q'});

    CHECK(h.Load("Y=Macro.Burst\nX=Macro.Loop\n[Macro.Burst]\nSteps=Key(F3,20)\nRepeat=2\nInterval=50\n"
                 "[Macro.Loop]\nSteps=Click(Middle,30)\nRepeat=Toggle\nInterval=30"));
    CHECK(h.Tick(y).held == std::vector<int>{114});
    CHECK(Empty(h.Tick(0, 20)) && Empty(h.Tick(0, 49)));
    CHECK(h.Tick(0, 1).held == std::vector<int>{114});
    CHECK(Empty(h.Tick(0, 20)) && Empty(h.Tick(0, 100)));
    CHECK(h.Tick(x).held == std::vector<int>{mouse_middle});
    CHECK(Empty(h.Tick(0, 30)));
    CHECK(h.Tick(0, 30).held == std::vector<int>{mouse_middle});
    CHECK(Empty(h.Tick(x)) && Empty(h.Tick(0, 1000)));

    CHECK(h.Load("LB=HoldLayer(Combat)\nY=Cycle(Q, W, E)\nX=Turbo(Mouse.Left,40,60)\n"
                 "[Layer.Combat]\nY=Cycle(2,3)\n"));
    CHECK(h.Tick(y).held == std::vector<int>{'Q'});
    CHECK(Empty(h.Tick()));
    CHECK(h.Tick(y).held == std::vector<int>{'W'});
    h.Tick();
    CHECK(h.Tick(lb | y).held == std::vector<int>{'2'});
    CHECK(Empty(h.Tick(lb, 300)) && !c.precision);
    CHECK(h.Tick(lb | y).held == std::vector<int>{'3'});
    h.Tick();
    CHECK(h.Tick(y).held == std::vector<int>{'E'});
    h.Tick();
    CHECK(h.Tick(y).held == std::vector<int>{'Q'});
    CHECK(h.Tick(x).held == std::vector<int>{mouse_left});
    CHECK(Empty(h.Tick(x, 40)) && Empty(h.Tick(x, 59)));
    CHECK(h.Tick(x, 1).held == std::vector<int>{mouse_left});
    CHECK(Empty(h.Tick()));
    c.Reset();
    h.Tick();
    CHECK(Empty(h.Tick(view | y)) && Empty(h.Tick(y)) && Empty(h.Tick()));
    CHECK(h.Tick(y).held == std::vector<int>{'Q'});

    CHECK(h.Load("A=Ctrl+Mouse.Left+Pad.X\nB=Mouse.Right"));
    auto frame = h.Tick(a | b, 16, true);
    CHECK(frame.macro_blocked && frame.held == std::vector<int>{mouse_right} && frame.pad == PadOutput{});
    CHECK(h.Tick(a | b).held == std::vector<int>{mouse_right});
    CHECK(Empty(h.Tick()));
    CHECK(h.Tick(a).held == std::vector<int>{control, mouse_left});
    CHECK(Empty(h.Tick(a, 16, true)) && Empty(h.Tick(a)));

    // During a wait, Win, loss of focus, disconnect, tray, and mode changes all kill the tail.
    for (int reason = 0; reason < 7; ++reason) {
        CHECK(h.Load("Y=Macro.Deferred\n[Macro.Deferred]\nSteps=Wait(100),Click(Left)"));
        CHECK(Empty(h.Tick(y)) && !c.MacroStatus().empty());
        switch (reason) {
        case 0:
            c.Reset();
            break;
        case 1:
            c.Tick({}, h.now += 10, {}, {});
            break;
        case 2:
            c.Tick({true}, h.now += 10, {}, {}, true);
            break;
        case 3:
            c.SetMode(Mode::off);
            break;
        case 4:
            CHECK(h.Tick(0, 16, true).macro_blocked);
            break;
        case 5:
            h.Tick(view | menu);
            break;
        case 6:
            h.Tick(view);
            break;
        }
        CHECK(c.MacroStatus().empty());
        CHECK(Empty(h.Tick(0, 1000)) && Empty(h.Tick(0, 1000)));
    }
    CHECK(h.Load("Adapter=CoH3\nY=None\nX=Macro.Aim\n[Macro.Aim]\nSteps=Down(Ctrl),Wait(100),Up(Ctrl)"));
    CHECK(h.Tick(x).held == std::vector<int>{game_control});
    CHECK(h.Tick(y).target && c.MacroStatus().empty());
    CHECK(Empty(h.Tick(0, 1000)));
    CHECK(h.Tick(a).held == std::vector<int>{mouse_left});
    CHECK(Empty(h.Tick()) && h.Tick().target);
    CHECK(h.Tick(rt).held == std::vector<int>{mouse_left});
    CHECK(h.Load("LeftStick=Pad.LeftStick\nRightStick=Pad.RightStick\nA=Pad.X+Pad.RT\n"
                 "Y=Macro.PadCombo\n[Macro.PadCombo]\nSteps=Pad(A+B,30), Stick(Right,200,-300,50)"));
    CHECK(c.game.UsesPad());
    frame = h.Tick(a | y, 16, false, 1, -1);
    CHECK(frame.pad.buttons == (controller_x | rt | a | b) && frame.pad.lx == 32767 && frame.pad.ry == 32767);
    CHECK(frame.held.empty() && !frame.dx && !frame.dy);
    CHECK(h.Tick(a, 30).pad.buttons == (controller_x | rt));
    CHECK(h.Tick().pad == PadOutput{0, 0, 0, 200, -300});
    CHECK(Empty(h.Tick(0, 50)));
    CHECK(h.Load("A=Pad.Up\nB=Pad.Down"));
    CHECK(Empty(h.Tick(a | b)));
    CHECK(h.Tick(b).pad.buttons == controller_dpad_down);

    CHECK(h.Load("LeftStick=WASD\nRightStick=Pointer\nMoveDown=Ctrl+S\nMoveRight=E"));
    auto walk = c.Tick({true, 0, 1, 0, -1, -1}, h.now += 16, {}, {0, 0, 1920, 1080});
    CHECK(walk.dx > 0 && !walk.dy && walk.held == std::vector<int>{'A', 'W'});
    walk = c.Tick({true, 0, 0, -1, 1, 1}, h.now += 16, {}, {0, 0, 1920, 1080});
    CHECK(walk.dy < 0 && !walk.dx && walk.held == std::vector<int>{control, 'E', 'S'});
    CHECK(Empty(h.Tick()));
    CHECK(h.Load("RightStick=None\nLeftStick=None"));
    CHECK(Empty(h.Tick(0, 16, false, 1, -1)));
    CHECK(h.Load("LT=Pad.RT\nRT=Pad.LT\nY=Macro.Trigger\n"
                 "[Macro.Trigger]\nSteps=Trigger(Right,180,48),Trigger(Left,80,32)"));
    auto pad = DecodeXbox(y, 100, 124, 0, 0, 0, 0);
    frame = c.Tick(pad, h.now += 16, {}, {});
    CHECK(frame.pad.right_trigger == 180 && frame.pad.left_trigger == 124 && !frame.pad.buttons);
    frame = c.Tick(pad, h.now += 48, {}, {});
    CHECK(frame.pad.right_trigger == 100 && frame.pad.left_trigger == 124);
    CHECK(h.Tick().pad.left_trigger == 80);
    CHECK(Empty(h.Tick(0, 32)));
    CHECK(h.Tick(lt).pad.buttons == rt); // digital DirectInput source
    CHECK(h.Load("A=Macro.Test\n[Macro.Test]\nSteps=Down(Shift+Pad.X), Wait(500), Up(Shift+Pad.X)"));
    frame = h.Tick(a);
    CHECK(frame.held == std::vector<int>{shift} && frame.pad.buttons == x);
    c.Reset(); // Foreground changed with A still pressed.
    std::istringstream replacement("A=Keyboard.Q");
    GameProfile next;
    CHECK(ReadProfile(replacement, &next, &h.error));
    c.game = next;
    CHECK(Empty(h.Tick(a, 1000)) && c.MacroStatus().empty());
    CHECK(Empty(h.Tick()) && h.Tick(a).held == std::vector<int>{'Q'});

    // Load the exact files installed beside navshift.exe in the same order.
    for (auto name : {"macros", "xbox"}) {
        GameProfile game;
        std::ifstream base("profiles/default.ini");
        CHECK(base && ReadProfile(base, &game, &h.error, ProfileScope::defaults));
        CHECK(!game.mapping && !game.UsesPad());
        std::ifstream profile("profiles/" + std::string(name) + ".example.ini");
        CHECK(profile && ReadProfile(profile, &game, &h.error) && game.mapping);
        c.SetMode(Mode::game);
        c.game = game;
        h.Tick();
        if (game.UsesPad()) {
            CHECK(std::string_view(name) == "xbox");
            CHECK(h.Tick(a | rt).pad.buttons == (a | rt));
            CHECK(Empty(h.Tick(y)));
            CHECK(h.Tick(y, 350).pad.buttons == a);
            CHECK(Empty(h.Tick(0, 80)));
            CHECK(h.Tick(0, 100).pad.buttons == b);
        } else {
            CHECK(std::string_view(name) == "macros");
            CHECK(Empty(h.Tick(y)));
            CHECK(h.Tick(y, 350).held == std::vector<int>{'A'});
            CHECK(Empty(h.Tick(0, 48)));
            CHECK(h.Tick(0, 80).held == std::vector<int>{mouse_left});
            CHECK(Empty(h.Tick(0, 48)));
            CHECK(h.Tick(lb | b).held == std::vector<int>{'W'});
        }
    }

    // Compile every copyable INI block in the guide shipped in the portable archive.
    std::ifstream guide("GameMacros.md");
    CHECK(guide);
    unsigned examples = 0;
    for (std::string line; std::getline(guide, line);) {
        if (Trim(line) != "~~~ini")
            continue;
        std::string profile;
        while (std::getline(guide, line) && Trim(line) != "~~~")
            profile += line + "\n";
        CHECK(guide && !profile.empty() && h.Load(profile));
        ++examples;
    }
    CHECK(examples >= 3);

    // Game-only definitions must have zero influence on App.
    c.SetMode(Mode::app);
    h.Tick();
    CHECK(h.Tick(y).scan && h.Tick(a).held == std::vector<int>{mouse_left});
    CHECK(h.Tick(x).held.empty() && c.panel() == Panel::keyboard);
    CHECK(h.Load("Y=Macro.Test\n[Macro.Test]\nSteps=Key(Q)"));
    const auto original = c.game.mapping;
    for (auto invalid : {"[Keyboard]\nF1=Q",
                         "[Mouse]\nX1=A",
                         "View=Q",
                         "Menu=Q",
                         "X+A+B=1",
                         "A=A+Win",
                         "DPadA=X",
                         "B.Release=Key(1)",
                         "Y=Turbo(X,30)",
                         "Y=Cycle(Q)",
                         "A=Mouse.B",
                         "Y=Macro.Missing",
                         "Speed=0",
                         "PulseMs=0",
                         "A=Q\nGamepad.A=F",
                         "Up=1\nDPadUp=Q",
                         "RB=Shift\nRB+X=Ctrl",
                         "A=Q\nA.Long=W",
                         "B.Double=A\nB.Release=Q",
                         "X=HoldLayer(NoSuchLayer)",
                         "Adapter=CoH3\nY=Q",
                         "RightStick=Pad.RightStick\nPanUp=A",
                         "A=Pad.Up+Pad.Down",
                         "RightStick=Pointer",
                         "LeftStick=Pad.RightStick",
                         "MoveUp=W",
                         "LeftStick=Pan",
                         "Adapter=CoH3\nLeftStick=WASD",
                         "RightStick=None\nPanLeft=A",
                         "[Macro.Bad]\nSteps=Trigger(Left,0,4)",
                         "[Macro.Bad]\nSteps=Trigger(Right,256,5)",
                         "[Macro.Bad]\nSteps=Down(Pad.LT),Trigger(Left,30,30),Up(Pad.LT)",
                         "[Macro.A]\nSteps=Wait(0)",
                         "[Macro.A]\nSteps=Key(Win)",
                         "[Macro.A]\nSteps=Click(Q)",
                         "[Macro.A]\nSteps=Up(Shift)",
                         "[Macro.A]\nSteps=Down(Ctrl),Tap(Ctrl),Up(Ctrl)",
                         "[Macro.A]\nSteps=Down(Pad.A)",
                         "[Macro.A]\nSteps=Wheel(-2),",
                         "[Macro.A]\nSteps=Key(A)\nRepeat=0",
                         "[Macro.A]\nSteps=Key(A)\nInterval=-1",
                         "[Macro.A]\nSteps=Call(B)\n[Macro.B]\nSteps=Call(A)",
                         "[Macro.C]\nSteps=Call(No)",
                         "A.Tap=Macro.C\n[Macro.C]\nSteps=Key(Q)\nRepeat=WhileHeld",
                         "[Macro.A]\nSteps=Move(1,2",
                         "[Macro.A]\nSteps=Run(cmd)",
                         "[Macro.A]\nSteps=Key(A,0)"}) {
        std::istringstream input(invalid);
        CHECK(!ReadProfile(input, &c.game, &h.error) && c.game.mapping == original);
        CHECK(h.error.find(L"Line ") == 0);
    }
    for (auto invalid : {"Y=Macro.Foo", "Y.Long=A", "X=Ctrl+Q", "X=Pad.A", "MoveUp=W", "[Gamepad]\nA=Q"}) {
        std::istringstream input(invalid);
        CHECK(!ReadProfile(input, &c.game, &h.error, ProfileScope::defaults));
    }
    std::cout << "macro_tests passed\n";
}
