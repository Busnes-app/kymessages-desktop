# Everything but main(): the tests load the same QML module.
qt_add_library(chatui STATIC App.cpp App.h Core.cpp Core.h RowModel.cpp RowModel.h
  theme/AppTheme.cpp theme/AppTheme.h theme/MaterialIconProvider.cpp theme/MaterialIconProvider.h
  theme/Theme.cpp theme/Theme.h theme/ThemePalette.cpp theme/ThemePalette.h)
file(GLOB qml_files RELATIVE "${CMAKE_CURRENT_SOURCE_DIR}" CONFIGURE_DEPENDS qml/*.qml qml/*.js)
foreach(file ${qml_files})
  get_filename_component(name ${file} NAME)
  set_source_files_properties(${file} PROPERTIES QT_RESOURCE_ALIAS ${name})
endforeach()
qt_add_qml_module(chatui URI com.kysecurity.chat VERSION 1.0
  OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/qml/com/kysecurity/chat" QML_FILES ${qml_files}
  IMPORTS QtQuick)
file(GLOB icons RELATIVE "${CMAKE_CURRENT_SOURCE_DIR}" CONFIGURE_DEPENDS qml/icons/*.svg)
qt_add_resources(chatui icons PREFIX "/" BASE qml FILES ${icons})
file(GLOB fonts CONFIGURE_DEPENDS "${PROJECT_SOURCE_DIR}/fonts/*/*.ttf")
foreach(file ${fonts})
  get_filename_component(name ${file} NAME)
  set_source_files_properties(${file} PROPERTIES QT_RESOURCE_ALIAS ${name})
endforeach()
qt_add_resources(chatui fonts PREFIX "/fonts" FILES ${fonts})
set(app_icon "${KY_BRAND_ICON_DIR}/hicolor/scalable/apps/com.kysecurity.chat.svg")
set_source_files_properties(${app_icon} PROPERTIES QT_RESOURCE_ALIAS appicon.svg)
qt_add_resources(chatui brand PREFIX "/brand" FILES ${app_icon})

target_compile_definitions(chatui PUBLIC
  KY_BRAND_KROTRI=${KY_BRAND_KROTRI} KY_BRAND_NAME="${KY_BRAND_NAME}" KY_BRAND_OPERATOR_LINE="${KY_BRAND_OPERATOR_LINE}"
  KY_BRAND_EULA_URL="${KY_BRAND_EULA_URL}" KY_BRAND_PRIVACY_URL="${KY_BRAND_PRIVACY_URL}" KY_VERSION="${KY_VERSION}")
target_include_directories(chatui PUBLIC "${CMAKE_CURRENT_SOURCE_DIR}" "${CMAKE_CURRENT_SOURCE_DIR}/theme" SYSTEM PRIVATE "${KY_CORE_DIR}")
add_dependencies(chatui kycore)
target_link_libraries(chatui PUBLIC Qt6::Quick Qt6::QuickControls2 Qt6::Svg KF6::I18n KF6::I18nQml KF6::Kirigami
  "${KY_CORE_DIR}/libkychat.a" "${KY_CRYPTO_LIB}" ${CMAKE_DL_LIBS} m)

qt_add_executable(kymessages main.cpp)
set_target_properties(kymessages PROPERTIES QT_QML_MODULE_NO_IMPORT_SCAN TRUE) # Qt and KDE's plugins load at run time
target_link_libraries(kymessages PRIVATE chatui chatuiplugin Qt6::Widgets KF6::DBusAddons KF6::Notifications)
install(TARGETS kymessages RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})

ky_brand_configure("${CMAKE_BINARY_DIR}/packaging")
install(DIRECTORY "${KY_BRAND_ICON_DIR}/hicolor" DESTINATION ${CMAKE_INSTALL_DATADIR}/icons)
install(FILES "${CMAKE_BINARY_DIR}/packaging/com.kysecurity.chat.desktop" DESTINATION ${CMAKE_INSTALL_DATADIR}/applications)
install(FILES "${CMAKE_BINARY_DIR}/packaging/com.kysecurity.chat.metainfo.xml" DESTINATION ${CMAKE_INSTALL_DATADIR}/metainfo)
install(FILES "${CMAKE_BINARY_DIR}/packaging/kymessages.notifyrc" DESTINATION ${CMAKE_INSTALL_DATADIR}/knotifications6)
