#pragma once

#include <QString>

class QQmlEngine;

// This app's own names. KyMessages and Krotri Chat can run side by side, so everything that is kept,
// or that others on the machine can see, comes from KY_APP_ID (packaging/app-id.json).
void identify(); // before anything asks for a folder or the session bus
QString dataFolder();
QString settingsFile();

// What the app and its tests both do before loading Main.qml: fonts, icons and translations.
void prepareEngine(QQmlEngine& engine);
