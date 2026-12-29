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

# The same with a password store that can refuse. The core reads the session bus's address when it
# starts, so each case gets its own here. It is a socket without a file, as this folder's path may be
# too long for one.
find_package(Qt6 REQUIRED COMPONENTS DBus)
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
set_target_properties(uitest screenshots keyringtest PROPERTIES QT_QML_MODULE_NO_IMPORT_SCAN TRUE)
