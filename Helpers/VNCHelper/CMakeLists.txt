cmake_minimum_required(VERSION 3.20)
project(DockmoorVNCHelper LANGUAGES C)

set(CMAKE_C_STANDARD 11)
set(CMAKE_C_STANDARD_REQUIRED ON)
set(CMAKE_C_EXTENSIONS OFF)

if(APPLE)
    set(CMAKE_OSX_DEPLOYMENT_TARGET "14.0" CACHE STRING "" FORCE)
endif()

find_package(PkgConfig REQUIRED)
pkg_check_modules(LIBVNCCLIENT REQUIRED IMPORTED_TARGET libvncclient)

add_executable(DockmoorVNCHelper
    main.c
    frame_ring.c
)

target_compile_options(DockmoorVNCHelper PRIVATE
    -Wall
    -Wextra
    -Wpedantic
    -Wno-c23-extensions
)

find_package(Threads REQUIRED)
target_link_libraries(DockmoorVNCHelper PRIVATE PkgConfig::LIBVNCCLIENT Threads::Threads)

set_target_properties(DockmoorVNCHelper PROPERTIES
    OUTPUT_NAME "DockmoorVNCHelper"
    RUNTIME_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}"
)
