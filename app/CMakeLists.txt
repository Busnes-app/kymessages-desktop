# Everything but main(): the tests load the same QML module.
qt_add_library(chatui STATIC App.cpp App.h Core.cpp Core.h RowModel.cpp RowModel.h
  theme/AppTheme.cpp theme/AppTheme.h theme/MaterialIconProvider.cpp theme/MaterialIconProvider.h
  theme/Theme.cpp theme/Theme.h theme/ThemePalette.cpp theme/ThemePalette.h)
file(GLOB qml_files RELATIVE "${CMAKE_CURRENT_SOURCE_DIR}" CONFIGURE_DEPENDS qml/*.qml qml/*.js)
foreach(file ${qml_files})
  get_filename_component(name ${file} NAME)
  set_source_files_properties(${file} PROPERTIES QT_RESOURCE_ALIAS ${name})
endforeach()
qt_add_qml_module(chatui URI ChatUi VERSION 1.0
  OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/qml/ChatUi" QML_FILES ${qml_files}
  IMPORTS QtQuick)
file(GLOB icons RELATIVE "${CMAKE_CURRENT_SOURCE_DIR}" CONFIGURE_DEPENDS qml/icons/*.svg)
qt_add_resources(chatui icons PREFIX "/" BASE qml FILES ${icons})
file(GLOB fonts CONFIGURE_DEPENDS "${PROJECT_SOURCE_DIR}/fonts/*/*.ttf")
foreach(file ${fonts})
  get_filename_component(name ${file} NAME)
  set_source_files_properties(${file} PROPERTIES QT_RESOURCE_ALIAS ${name})
endforeach()
qt_add_resources(chatui fonts PREFIX "/fonts" FILES ${fonts})
set(app_icon "${KY_BRAND_ICON_DIR}/hicolor/scalable/apps/app.svg")
set_source_files_properties(${app_icon} PROPERTIES QT_RESOURCE_ALIAS appicon.svg)
qt_add_resources(chatui brand PREFIX "/brand" FILES ${app_icon})

target_compile_definitions(chatui PUBLIC
  KY_BRAND_KROTRI=${KY_BRAND_KROTRI} KY_BRAND_NAME="${KY_BRAND_NAME}" KY_BRAND_OPERATOR_LINE="${KY_BRAND_OPERATOR_LINE}"
  KY_APP_ID="${KY_APP_ID}" KY_APP_DOMAIN="${KY_APP_DOMAIN}" KY_APP_SHORT="${KY_APP_SHORT}" KY_EXECUTABLE="${KY_EXECUTABLE}"
  KY_BRAND_EULA_URL="${KY_BRAND_EULA_URL}" KY_BRAND_PRIVACY_URL="${KY_BRAND_PRIVACY_URL}" KY_VERSION="${KY_VERSION}")
target_include_directories(chatui PUBLIC "${CMAKE_CURRENT_SOURCE_DIR}" "${CMAKE_CURRENT_SOURCE_DIR}/theme" SYSTEM PUBLIC "${KY_CORE_DIR}")
add_dependencies(chatui kycore)
target_link_libraries(chatui PUBLIC Qt6::Quick Qt6::QuickControls2 Qt6::Svg KF6::I18n KF6::I18nQml KF6::Kirigami
  "${KY_CORE_DIR}/libkychat.a" "${KY_CRYPTO_LIB}" ${CMAKE_DL_LIBS} m)

qt_add_executable(chat main.cpp)
set_target_properties(chat PROPERTIES OUTPUT_NAME "${KY_EXECUTABLE}" QT_QML_MODULE_NO_IMPORT_SCAN TRUE) # Qt and KDE's plugins load at run time
target_link_libraries(chat PRIVATE chatui chatuiplugin Qt6::Widgets KF6::DBusAddons KF6::Notifications)
install(TARGETS chat RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})

ky_brand_configure("${CMAKE_BINARY_DIR}/packaging")
file(GLOB_RECURSE icons RELATIVE "${KY_BRAND_ICON_DIR}" CONFIGURE_DEPENDS "${KY_BRAND_ICON_DIR}/hicolor/*")
foreach(file ${icons})
  get_filename_component(folder ${file} DIRECTORY)
  get_filename_component(type ${file} EXT)
  install(FILES "${KY_BRAND_ICON_DIR}/${file}" DESTINATION ${CMAKE_INSTALL_DATADIR}/icons/${folder} RENAME ${KY_APP_ID}${type})
endforeach()
install(FILES "${CMAKE_BINARY_DIR}/packaging/${KY_APP_ID}.desktop" DESTINATION ${CMAKE_INSTALL_DATADIR}/applications)
install(FILES "${CMAKE_BINARY_DIR}/packaging/${KY_APP_ID}.metainfo.xml" DESTINATION ${CMAKE_INSTALL_DATADIR}/metainfo)
install(FILES "${CMAKE_BINARY_DIR}/packaging/${KY_EXECUTABLE}.notifyrc" DESTINATION ${CMAKE_INSTALL_DATADIR}/knotifications6)
