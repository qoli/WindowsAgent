cmake_minimum_required(VERSION 3.24)

project(Navshift VERSION 0.1.0 LANGUAGES CXX RC)

add_executable(navshift WIN32
    src/main.cpp
    src/controller_input.cpp
    src/controller_input.h
    src/cursor_geometry.cpp
    src/cursor_geometry.h
    src/hud_scene.cpp
    src/hud_scene.h
    src/hud_window.cpp
    src/hud_window.h
    src/omniparser_ui_adapter.cpp
    src/omniparser_ui_adapter.h
    src/synthetic_ui_adapter.cpp
    src/synthetic_ui_adapter.h
    src/ui_snapshot.cpp
    src/ui_snapshot.h
    src/ui_types.h
    resources/Navshift.rc
    resources/app.manifest
)

target_compile_features(navshift PRIVATE cxx_std_20)
target_compile_definitions(navshift PRIVATE
    UNICODE
    _UNICODE
    WIN32_LEAN_AND_MEAN
    NOMINMAX
    _WIN32_WINNT=0x0A00
)

if(MSVC)
    target_compile_options(navshift PRIVATE /W4 /WX /permissive- /utf-8)
else()
    target_compile_options(navshift PRIVATE -Wall -Wextra -Wpedantic -Werror)
    target_link_options(navshift PRIVATE -municode -static)
endif()

target_link_libraries(navshift PRIVATE
    d2d1
    dinput8
    dwrite
    dxguid
    gdi32
    ole32
    shell32
    shlwapi
    user32
)

include(CTest)
if(BUILD_TESTING)
    add_executable(hud_scene_tests
        tests/hud_scene_tests.cpp
        src/cursor_geometry.cpp
        src/hud_scene.cpp
        src/omniparser_ui_adapter.cpp
        src/synthetic_ui_adapter.cpp
        src/ui_snapshot.cpp
    )
    target_compile_features(hud_scene_tests PRIVATE cxx_std_20)
    target_include_directories(hud_scene_tests PRIVATE src)
    if(MSVC)
        target_compile_options(hud_scene_tests PRIVATE /W4 /WX /permissive- /utf-8)
    else()
        target_compile_options(hud_scene_tests PRIVATE -Wall -Wextra -Wpedantic -Werror)
        target_link_options(hud_scene_tests PRIVATE -static)
    endif()
    add_test(NAME hud_scene_tests COMMAND hud_scene_tests)
endif()
