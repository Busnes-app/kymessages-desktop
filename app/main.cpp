#include "App.h"
#include "Core.h"
#include "theme/Theme.h"

#include <KDBusService>
#include <KLocalizedString>
#include <KNotification>

#include <QApplication>
#include <QIcon>
#include <QPointer>
#include <QQmlApplicationEngine>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtQml/QQmlExtensionPlugin>

Q_IMPORT_QML_PLUGIN(ChatUiPlugin)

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
    // Qt would keep compiled screens and match them by file date. In a Flatpak all files have the same
    // date, so an update could show old screens. The app's own are compiled into it.
    qputenv("QML_DISK_CACHE", "aot");
    QApplication app(argc, argv);
    identify();
    app.setApplicationDisplayName(QStringLiteral(KY_BRAND_NAME));
    app.setApplicationVersion(QStringLiteral(KY_VERSION));
    app.setWindowIcon(QIcon(QStringLiteral(":/brand/appicon.svg")));
    app.setQuitOnLastWindowClosed(false); // Main.qml decides
    KDBusService service(KDBusService::Unique);

    Core core(dataFolder());
    Theme theme(settingsFile());

    QQuickStyle::setStyle(QStringLiteral("Basic"));
    QQmlApplicationEngine engine;
    prepareEngine(engine);
    engine.loadFromModule("ChatUi", "Main");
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
        shown->setComponentName(QStringLiteral(KY_EXECUTABLE));
        shown->setTitle(i18n("New messages"));
        shown->setText(i18n("Open %1 to read them.", QStringLiteral(KY_BRAND_NAME)));
        shown->setIconName(QStringLiteral(KY_APP_ID));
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
