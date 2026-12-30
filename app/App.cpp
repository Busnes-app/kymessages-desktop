#include "App.h"

#include "theme/MaterialIconProvider.h"

#include <KLocalizedQmlContext>
#include <KLocalizedString>

#include <QDirIterator>
#include <QFontDatabase>
#include <QQmlEngine>

void prepareEngine(QQmlEngine& engine)
{
    KLocalizedString::setApplicationDomain("kymessages");
    for (QDirIterator it(QStringLiteral(":/fonts")); it.hasNext();)
        QFontDatabase::addApplicationFont(it.next());
    KLocalization::setupLocalizedContext(&engine);
    engine.addImageProvider(QStringLiteral("icon"), new MaterialIconProvider);
}
