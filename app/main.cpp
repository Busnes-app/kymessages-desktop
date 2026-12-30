#include "App.h"
#include "Core.h"
#include "theme/Theme.h"

#include <KDBusService>
#include <KLocalizedString>
#include <KNotification>

#include <QApplication>
#include <QDir>
#include <QIcon>
#include <QPointer>
#include <QQmlApplicationEngine>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QStandardPaths>
#include <QtQml/QQmlExtensionPlugin>

Q_IMPORT_QML_PLUGIN(com_kysecurity_chatPlugin)

namespace {

QQuickWindow* mainWindow(const QQmlApplicationEngine& engine)
{
    return engine.rootObjects().isEmpty() ? nullptr : qobject_cast<QQuickWindow*>(engine.rootObjects().constFirst());
}

void activate(const QQmlApplicationEngine& engine)
{
    if (QQuickWindow* window = mainWindow(engine)) {
        window->setWindowStates(window->windowStates() & ~Qt::WindowMinimized);
        window->show();
        window->raise();
        window->requestActivate();
    }
}

} // namespace

int main(int argc, char* argv[])
{
    QApplication app(argc, argv);
    // Identifiers, the same for every brand. The first two make the D-Bus name com.kysecurity.chat.
    app.setOrganizationDomain(QStringLiteral("kysecurity.com"));
    app.setApplicationName(QStringLiteral("chat"));
    app.setDesktopFileName(QStringLiteral("com.kysecurity.chat"));
    app.setApplicationDisplayName(QStringLiteral(KY_BRAND_NAME));
    app.setApplicationVersion(QStringLiteral(KY_VERSION));
    app.setWindowIcon(QIcon(QStringLiteral(":/brand/appicon.svg")));
    app.setQuitOnLastWindowClosed(false); // Main.qml decides
    KDBusService service(KDBusService::Unique);

    const auto dir = [](QStandardPaths::StandardLocation place) {
        return QStandardPaths::writableLocation(place) + QStringLiteral("/com.kysecurity.chat");
    };
    Core core(dir(QStandardPaths::GenericDataLocation));
    Theme theme(dir(QStandardPaths::GenericConfigLocation) + QStringLiteral("/settings.ini"));

    QQuickStyle::setStyle(QStringLiteral("Basic"));
    QQmlApplicationEngine engine;
    prepareEngine(engine);
    engine.loadFromModule("com.kysecurity.chat", "Main");
    if (engine.rootObjects().isEmpty())
        return 1;
    QObject::connect(&service, &KDBusService::activateRequested, &app, [&engine] { activate(engine); });

    // A notification says that there are messages and nothing about them.
    QPointer<KNotification> shown;
    const auto clear = [&shown] {
        if (shown)
            shown->close();
    };
    QObject::connect(&core, &Core::event, &app, [&](const QString& name) {
        const QQuickWindow* window = mainWindow(engine);
        if (name != QLatin1String("newMessages") || shown || (window && window->isActive()))
            return;
        shown = new KNotification(QStringLiteral("newMessage"));
        shown->setComponentName(QStringLiteral("kymessages"));
        shown->setTitle(i18n("New messages"));
        shown->setText(i18n("Open %1 to read them.", QStringLiteral(KY_BRAND_NAME)));
        shown->setIconName(QStringLiteral("com.kysecurity.chat"));
        QObject::connect(shown->addDefaultAction(i18n("Open")), &KNotificationAction::activated, &app, [&engine] { activate(engine); });
        shown->sendEvent();
    });
    QObject::connect(&core, &Core::unreadChanged, &app, [&] {
        if (core.unread() == 0)
            clear();
    });
    const int code = app.exec();
    clear();
    return code;
}
