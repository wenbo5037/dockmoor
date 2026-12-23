cmake_minimum_required(VERSION 3.20)
project(DockmoorRDPHelper LANGUAGES C)

set(CMAKE_C_STANDARD 11)
set(CMAKE_C_STANDARD_REQUIRED ON)
set(CMAKE_C_EXTENSIONS OFF)

if(APPLE)
    set(CMAKE_OSX_DEPLOYMENT_TARGET "14.0" CACHE STRING "" FORCE)
endif()

find_package(PkgConfig REQUIRED)
pkg_check_modules(FREERDP3 REQUIRED IMPORTED_TARGET freerdp3)

add_executable(DockmoorRDPHelper
    main.c
    frame_ring.c
)

target_compile_options(DockmoorRDPHelper PRIVATE
    -Wall
    -Wextra
    -Wpedantic
    -Wno-c23-extensions
)

find_package(Threads REQUIRED)
target_link_libraries(DockmoorRDPHelper PRIVATE PkgConfig::FREERDP3 Threads::Threads)

set_target_properties(DockmoorRDPHelper PROPERTIES
    OUTPUT_NAME "DockmoorRDPHelper"
    RUNTIME_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}"
)