# cappi 的 CMake 构建入口（不需要 C 编译器，只负责调度 go build）
# 用法：
#   cmake -B build
#   cmake --build build          # 产物：build/cappi
#   cmake --build build -t test  # 跑测试
#   cmake --install build        # 可选：cmake --install build --prefix ~/.local
cmake_minimum_required(VERSION 3.20)
project(cappi LANGUAGES NONE)

find_program(GO_EXECUTABLE NAMES go REQUIRED)

# 版本号：优先用 -DCAPPI_VERSION=x.y.z，其次 git describe --tags --always --dirty，最后留空沿用 main.go 默认 dev
set(CAPPI_VERSION "" CACHE STRING "注入 main.version 的版本号（默认取 git tag）")
if(NOT CAPPI_VERSION)
  execute_process(
    COMMAND git describe --tags --always --dirty
    WORKING_DIRECTORY ${CMAKE_SOURCE_DIR}
    OUTPUT_VARIABLE _cappi_tag
    OUTPUT_STRIP_TRAILING_WHITESPACE
    RESULT_VARIABLE _cappi_rc
    ERROR_QUIET)
  if(_cappi_rc EQUAL 0)
    string(REGEX REPLACE "^v" "" CAPPI_VERSION "${_cappi_tag}")
  endif()
endif()

set(CAPPI_LDFLAGS "-s -w")
if(CAPPI_VERSION)
  string(APPEND CAPPI_LDFLAGS " -X main.version=${CAPPI_VERSION}")
endif()

set(CAPPI_BINARY "${CMAKE_BINARY_DIR}/cappi")

# 收集 Go 源码，任一文件变化都会触发重新编译
file(GLOB_RECURSE CAPPI_GO_SOURCES CONFIGURE_DEPENDS
  "${CMAKE_SOURCE_DIR}/cmd/*.go"
  "${CMAKE_SOURCE_DIR}/internal/*.go")

add_custom_command(
  OUTPUT ${CAPPI_BINARY}
  COMMAND ${CMAKE_COMMAND} -E env CGO_ENABLED=0
          ${GO_EXECUTABLE} build -ldflags ${CAPPI_LDFLAGS}
          -o ${CAPPI_BINARY} ./cmd/cappi
  WORKING_DIRECTORY ${CMAKE_SOURCE_DIR}
  DEPENDS ${CAPPI_GO_SOURCES}
          ${CMAKE_SOURCE_DIR}/go.mod
          ${CMAKE_SOURCE_DIR}/go.sum
  COMMENT "编译 cappi"
  VERBATIM)

# 目标名不能和产物文件名相同，否则 make 会报循环依赖
add_custom_target(cappi_build ALL DEPENDS ${CAPPI_BINARY})

add_custom_target(test
  COMMAND ${GO_EXECUTABLE} test ./...
  WORKING_DIRECTORY ${CMAKE_SOURCE_DIR}
  USES_TERMINAL
  VERBATIM)

add_custom_target(distclean
  COMMAND ${CMAKE_COMMAND} -E rm -f ${CAPPI_BINARY}
  VERBATIM)

install(PROGRAMS ${CAPPI_BINARY} DESTINATION bin)
