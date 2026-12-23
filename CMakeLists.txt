cmake_minimum_required(VERSION 3.25)
# The version's one home. The metainfo's newest <release> takes it from here.
project(kymessages VERSION 0.1.0 LANGUAGES CXX)
set(KY_VERSION "${PROJECT_VERSION}")

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_AUTOMOC ON)
if(NOT CMAKE_BUILD_TYPE)
  set(CMAKE_BUILD_TYPE RelWithDebInfo)
endif()
add_compile_options(-Wall -Wextra -Wshadow -Wnon-virtual-dtor -Woverloaded-virtual -fstack-protector-strong -fno-common)
add_compile_definitions(_GLIBCXX_ASSERTIONS $<$<NOT:$<CONFIG:Debug>>:_FORTIFY_SOURCE=3>)
add_link_options(-Wl,-z,relro -Wl,-z,now -Wl,-z,noexecstack)

find_package(Qt6 6.8 REQUIRED COMPONENTS Core DBus Gui Qml Quick QuickControls2 Svg Widgets Test)
find_package(KF6Kirigami REQUIRED)
find_package(KF6I18n REQUIRED)
find_package(KF6DBusAddons REQUIRED)
find_package(KF6Notifications REQUIRED)
qt_policy(SET QTP0001 NEW)
qt_policy(SET QTP0004 NEW)
include(GNUInstallDirs)

include(packaging/brand/brand.cmake)
message(STATUS "brand: ${KY_BRAND} (${KY_BRAND_NAME}, ${KY_APP_ID})")

# KY_LOCAL_TEST lets a self-hosted (ky) build reach a test server on this machine over http.
# The core refuses to compile it into a Krotri build.
option(KY_LOCAL_TEST "Allow http:// to loopback (ky brand only, never for release)" OFF)
set(KY_GO_TAGS "$<IF:$<STREQUAL:${KY_BRAND},ky>,ky,krotri>$<$<BOOL:${KY_LOCAL_TEST}>:,kylocaltest>")

# --- The core: vodozemac behind a C interface (Rust), linked into the Go core, as one archive ---
find_program(CARGO cargo REQUIRED)
find_program(GO go REQUIRED)
option(KY_OFFLINE "Build the core without the network (Flatpak)" OFF)
set(KY_CRYPTO_LIB "${PROJECT_SOURCE_DIR}/native/kymessages-crypto/target/release/libkymessages_crypto.a")
add_custom_target(kycrypto
  COMMAND "${CARGO}" build --release --locked $<$<BOOL:${KY_OFFLINE}>:--offline>
  WORKING_DIRECTORY "${PROJECT_SOURCE_DIR}/native/kymessages-crypto"
  BYPRODUCTS "${KY_CRYPTO_LIB}" COMMAND_EXPAND_LISTS VERBATIM)
set(KY_CORE_DIR "${CMAKE_BINARY_DIR}/core")
add_custom_target(kycore # go decides what is out of date
  COMMAND "${CMAKE_COMMAND}" -E env CGO_ENABLED=1 "${GO}" build -trimpath -buildmode=c-archive
    -tags "${KY_GO_TAGS}" -o "${KY_CORE_DIR}/libkychat.a" ./capi
  WORKING_DIRECTORY "${PROJECT_SOURCE_DIR}/core"
  BYPRODUCTS "${KY_CORE_DIR}/libkychat.a" "${KY_CORE_DIR}/libkychat.h" VERBATIM)
add_dependencies(kycore kycrypto)

add_subdirectory(app)
ki18n_install(po)
include(CTest)
if(BUILD_TESTING)
  add_subdirectory(tests)
endif()
