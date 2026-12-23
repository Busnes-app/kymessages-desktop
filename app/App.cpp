#include "App.h"

#include "theme/MaterialIconProvider.h"

#include <KLocalizedQmlContext>
#include <KLocalizedString>

#include <QDirIterator>
#include <QGuiApplication>
#include <QFontDatabase>
#include <QQmlEngine>
#include <QStandardPaths>

void identify()
{
    // KDBusService makes the D-Bus name from these two: it is the app ID.
    QCoreApplication::setOrganizationDomain(QStringLiteral(KY_APP_DOMAIN));
    QCoreApplication::setApplicationName(QStringLiteral(KY_APP_SHORT));
    // The short name is the same in both apps. With this, Qt's own cache folder is not.
    QCoreApplication::setOrganizationName(QStringLiteral(KY_APP_ID));
    QGuiApplication::setDesktopFileName(QStringLiteral(KY_APP_ID));
}

static QString folder(QStandardPaths::StandardLocation place)
{
    return QStandardPaths::writableLocation(place) + QStringLiteral("/" KY_APP_ID);
}

QString dataFolder() { return folder(QStandardPaths::GenericDataLocation); }
QString settingsFile() { return folder(QStandardPaths::GenericConfigLocation) + QStringLiteral("/settings.ini"); }

void prepareEngine(QQmlEngine& engine)
{
    KLocalizedString::setApplicationDomain("kymessages");
    for (QDirIterator it(QStringLiteral(":/fonts")); it.hasNext();)
        QFontDatabase::addApplicationFont(it.next());
    KLocalization::setupLocalizedContext(&engine);
    engine.addImageProvider(QStringLiteral("icon"), new MaterialIconProvider);
}
