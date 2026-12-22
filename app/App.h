#pragma once

class QQmlEngine;

// What the app and its tests both do before loading Main.qml: fonts, icons and translations.
void prepareEngine(QQmlEngine& engine);
