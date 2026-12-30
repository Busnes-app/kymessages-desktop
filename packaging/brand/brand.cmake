# The build's brand: KY_BRAND=krotri (hosted, the default) or ky (self-hosted).
#
# brand.json (Ky) and brand-krotri.json are verbatim copies from ky-ui a24f350. Refresh both:
#   git -C <ky-ui> show origin/main:src/brand.json > packaging/brand/brand.json
#   git -C <ky-ui> show origin/main:src/brand-krotri.json > packaging/brand/brand-krotri.json
#
# The brand picks names, the default theme pair, the icon, the legal links and how people sign in.
#
# The two brands are two apps that can be installed side by side and share nothing.
# packaging/app-id.json is the one place for their IDs. Everything that tells them apart is made
# from it here: Flatpak, D-Bus, desktop, AppStream, icon, executable and notification names, the
# keyring service, and the data, settings and cache folders. An ID never changes once released:
# people would lose their data and their updates.
#
# Included by CMakeLists.txt. Also a script, to check the metadata without building:
#   cmake -DKY_BRAND_OUT=<dir> [-DKY_BRAND=ky] -P packaging/brand/brand.cmake
if(NOT CMAKE_SCRIPT_MODE_FILE)
  set(KY_BRAND krotri CACHE STRING "Product brand: krotri (hosted) or ky (self-hosted)")
  set_property(CACHE KY_BRAND PROPERTY STRINGS krotri ky)
elseif(NOT DEFINED KY_BRAND)
  set(KY_BRAND krotri)
endif()
if(KY_BRAND STREQUAL "krotri")
  set(KY_BRAND_KROTRI 1)
  set(_ky_file "${CMAKE_CURRENT_LIST_DIR}/brand-krotri.json")
  set(KY_BRAND_ICON_DIR "${CMAKE_CURRENT_LIST_DIR}/../flatpak/icons-krotri")
elseif(KY_BRAND STREQUAL "ky")
  set(KY_BRAND_KROTRI 0)
  set(_ky_file "${CMAKE_CURRENT_LIST_DIR}/brand.json")
  set(KY_BRAND_ICON_DIR "${CMAKE_CURRENT_LIST_DIR}/../flatpak/icons")
else()
  message(FATAL_ERROR "KY_BRAND must be krotri or ky, not '${KY_BRAND}'")
endif()
if(NOT CMAKE_SCRIPT_MODE_FILE)
  set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS "${_ky_file}" "${CMAKE_CURRENT_LIST_DIR}/../app-id.json")
endif()

file(READ "${CMAKE_CURRENT_LIST_DIR}/../app-id.json" _ky_ids)
string(JSON KY_APP_ID GET "${_ky_ids}" ${KY_BRAND})
string(JSON _ky_id GET "${_ky_ids}" ky)
if(NOT KY_APP_ID MATCHES "^(([a-z]+)\\.([a-z]+))\\.([a-z]+)$")
  message(FATAL_ERROR "'${KY_APP_ID}' is not an app ID of three lower-case words")
endif()
set(KY_APP_VENDOR "${CMAKE_MATCH_1}")
set(KY_APP_DOMAIN "${CMAKE_MATCH_3}.${CMAKE_MATCH_2}") # with KY_APP_SHORT it makes the D-Bus name
set(KY_APP_SHORT "${CMAKE_MATCH_4}")
if(KY_BRAND_KROTRI)
  if(KY_APP_ID STREQUAL _ky_id)
    message(FATAL_ERROR "Krotri Chat cannot have KyMessages' ID: one would replace the other")
  endif()
  set(KY_EXECUTABLE "krotri-${KY_APP_SHORT}")
else()
  set(KY_EXECUTABLE kymessages)
endif()

file(READ "${_ky_file}" _ky_json)
string(JSON KY_BRAND_NAME GET "${_ky_json}" products kymessage name)
string(JSON KY_BRAND_LAUNCHER_LABEL GET "${_ky_json}" products kymessage launcherLabel)
string(JSON KY_BRAND_OPERATOR_LINE GET "${_ky_json}" strings operatorLine)
string(JSON KY_BRAND_OPERATOR GET "${_ky_json}" operator)
if(KY_BRAND_OPERATOR STREQUAL "")
  # The self-hosted brand has no operator; AppStream still needs a developer name.
  string(JSON KY_BRAND_OPERATOR GET "${_ky_json}" technology)
endif()
foreach(_ky_link eula privacy)
  string(TOUPPER "KY_BRAND_${_ky_link}_URL" _ky_var)
  string(JSON ${_ky_var} ERROR_VARIABLE _ky_missing GET "${_ky_json}" legal ${_ky_link})
  if(_ky_missing)
    set(${_ky_var} "") # the self-hosted brand has no legal pages
  endif()
endforeach()

set(_ky_flatpak "${CMAKE_CURRENT_LIST_DIR}/../flatpak")
if(KY_BRAND_KROTRI)
  set(KY_BRAND_ACCOUNTS "Signing in with a Krotri Account is not available on Linux yet. You can sign in to a self-hosted KyMessages server, or try the demo with sample chats, which stays on the device.")
else()
  set(KY_BRAND_ACCOUNTS "Sign in to your own server with a password and a second step, or pair the device with a code from the web app. A demo with sample chats needs no server.")
endif()
function(ky_brand_configure out)
  foreach(file desktop metainfo.xml yaml)
    configure_file("${_ky_flatpak}/app.${file}.in" "${out}/${KY_APP_ID}.${file}" @ONLY)
  endforeach()
  configure_file("${_ky_flatpak}/app.notifyrc.in" "${out}/${KY_EXECUTABLE}.notifyrc" @ONLY)
endfunction()

if(CMAKE_SCRIPT_MODE_FILE)
  ky_brand_configure("${KY_BRAND_OUT}")
endif()
