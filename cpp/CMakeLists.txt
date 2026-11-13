cmake_minimum_required(VERSION 3.28)
project(cpp)

set(CMAKE_CXX_STANDARD 17)

include(FetchContent)
FetchContent_Declare(
    SFML
    GIT_REPOSITORY https://github.com/SFML/SFML.git
    GIT_TAG 3.0.0
)
FetchContent_MakeAvailable(SFML)

add_executable(cpp main.cpp)

target_include_directories(cpp PUBLIC ${CMAKE_SOURCE_DIR}/include)
target_include_directories(cpp PRIVATE ${CMAKE_SOURCE_DIR}/third_party ${SFML_INCLUDE_DIR})

target_link_libraries(cpp PRIVATE SFML::Graphics SFML::Audio SFML::Network)