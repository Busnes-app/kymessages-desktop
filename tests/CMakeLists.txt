# The UI over the real core, offscreen. Each case is a test of its own, so ctest -j runs them
# side by side.
qt_add_executable(uitest UiTest.cpp Ui.h)
target_link_libraries(uitest PRIVATE chatui chatuiplugin Qt6::Test Qt6::Widgets)
file(STRINGS UiTest.cpp cases REGEX "^    void [a-zA-Z]+\\(\\)$")
foreach(case ${cases})
  string(REGEX REPLACE "^    void ([a-zA-Z]+)\\(\\)$" "\\1" case "${case}")
  set(rows "")
  if(case MATCHES "^(signInPage|everyPageFits)$")
    set(rows :phone :landscape :tablet :desktop)
  endif()
  foreach(row IN LISTS rows ITEMS "")
    if(rows AND NOT row)
      continue()
    endif()
    add_test(NAME ui.${case}${row} COMMAND uitest ${case}${row})
    set_tests_properties(ui.${case}${row} PROPERTIES TIMEOUT 120
      ENVIRONMENT "QT_QPA_PLATFORM=offscreen;QT_QUICK_BACKEND=software;LANGUAGE=en;LC_ALL=C.UTF-8;QT_SCALE_FACTOR=1")
  endforeach()
endforeach()

qt_add_executable(screenshots Screenshots.cpp Ui.h)
target_link_libraries(screenshots PRIVATE chatui chatuiplugin Qt6::Test Qt6::Widgets)
set_target_properties(uitest screenshots PROPERTIES QT_QML_MODULE_NO_IMPORT_SCAN TRUE)

qt_add_executable(twoapps TwoAppsTest.cpp)
target_link_libraries(twoapps PRIVATE chatui chatuiplugin Qt6::DBus Qt6::Test)
target_compile_definitions(twoapps PRIVATE KY_APP="$<TARGET_FILE:chat>")
set_target_properties(twoapps PROPERTIES QT_QML_MODULE_NO_IMPORT_SCAN TRUE)
add_dependencies(twoapps chat)
add_test(NAME twoapps COMMAND twoapps)
set_tests_properties(twoapps PROPERTIES TIMEOUT 120 ENVIRONMENT "QT_QPA_PLATFORM=offscreen;QT_QUICK_BACKEND=software;LC_ALL=C.UTF-8")
add_test(NAME installed COMMAND "${CMAKE_COMMAND}" -DBRAND=${KY_BRAND} "-DBUILD=${CMAKE_BINARY_DIR}" "-DOUT=${CMAKE_BINARY_DIR}/installed"
  -P "${CMAKE_CURRENT_SOURCE_DIR}/installed.cmake")

# The UI again, with a password store that can refuse. The core reads the session bus's address when it
# starts, so each case gets its own here. It is a socket without a file, as this folder's path may be
# too long for one.
qt_add_executable(keyringtest KeyringTest.cpp Keyring.h Ui.h)
target_link_libraries(keyringtest PRIVATE chatui chatuiplugin Qt6::DBus Qt6::Test Qt6::Widgets)
string(MD5 here "${CMAKE_BINARY_DIR}")
foreach(case signOutRefused endedThenSignOut removeRefused)
  foreach(row phone landscape tablet desktop)
    add_test(NAME keyring.${case}:${row} COMMAND keyringtest ${case}:${row})
    set_tests_properties(keyring.${case}:${row} PROPERTIES TIMEOUT 120
      ENVIRONMENT "DBUS_SESSION_BUS_ADDRESS=unix:abstract=chat-test-${here}-${case}-${row};QT_QPA_PLATFORM=offscreen;QT_QUICK_BACKEND=software;LANGUAGE=en;LC_ALL=C.UTF-8;QT_SCALE_FACTOR=1")
  endforeach()
endforeach()
set_target_properties(keyringtest PROPERTIES QT_QML_MODULE_NO_IMPORT_SCAN TRUE)
