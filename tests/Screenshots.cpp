// Draws the app offscreen over its demo: screenshots <folder> <width>x<height> <light|dark>.
// scripts/screenshots.sh runs it for each size and theme.
#include "Ui.h"

#include <QQuickStyle>
#include <QtQml/QQmlExtensionPlugin>

Q_IMPORT_QML_PLUGIN(com_kysecurity_chatPlugin)

int main(int argc, char* argv[])
{
    QApplication app(argc, argv);
    QQuickStyle::setStyle(QStringLiteral("Basic"));
    const QStringList args = app.arguments();
    if (args.size() != 4)
        qFatal("usage: screenshots <folder> <width>x<height> <light|dark>");
    const QStringList size = args[2].split(QLatin1Char('x'));
    Ui ui({size.value(0).toInt(), size.value(1).toInt()});
    ui.theme.setMode(args[3]);
    const auto shot = [&](const char* name) {
        QTest::mouseMove(ui.window, {1, 1});
        Ui::settle(700); // tooltips and transitions are over
        const QString file = QStringLiteral("%1/chat-%2-%3-%4.png").arg(args[1], QString::fromLatin1(name), args[2], args[3]);
        if (!ui.window->grabWindow().save(file))
            qFatal("cannot write %s", qPrintable(file));
    };
    const bool split = ui.window->width() >= 840;
    const auto back = [&] {
        if (!split)
            ui.click(QStringLiteral("back"));
    };

    shot("signin");
#if KY_BRAND_KROTRI
    ui.click(QStringLiteral("useSelfHosted"));
    shot("selfhosted");
    ui.type(QStringLiteral("chat.krotri.app"));
    ui.click(QStringLiteral("continue"));
    shot("refused");
#endif
    ui.click(QStringLiteral("usePairing"));
    shot("pair");
#if KY_BRAND_KROTRI
    ui.click(QStringLiteral("backToServer"));
    ui.click(QStringLiteral("backToStart"));
#endif
    ui.click(QStringLiteral("tryDemo"));
    ui.wait(QStringLiteral("room-general"));
    shot("list");
    ui.click(QStringLiteral("room-general"));
    ui.wait(QStringLiteral("messageMenu"));
    ui.click(QStringLiteral("composer"));
    ui.type(QStringLiteral("Thanks, all green here too: https://example.com/notes"));
    ui.key(Qt::Key_Return);
    ui.click(QStringLiteral("send"));
    shot("conversation");
    ui.click(QStringLiteral("messageMenu"));
    shot("actions");
    ui.click(QStringLiteral("actReply"));
    shot("reply");
    ui.key(Qt::Key_Escape);
    // States the demo does not reach by itself.
    if (QObject* conversation = ui.wait(QStringLiteral("conversation"))) {
        conversation->setProperty("conflict", QVariantMap{{QStringLiteral("now"), QStringLiteral("Thanks, all green on the phone too.")}, {QStringLiteral("edited"), 1}});
        shot("conflict");
        conversation->setProperty("conflict", QVariant::fromValue(nullptr));
    }
    ui.click(QStringLiteral("verifyKeys"));
    ui.wait(QStringLiteral("safetyNumber"));
    shot("verify");
    ui.key(Qt::Key_Escape);
    back();
    ui.click(QStringLiteral("newChat"));
    ui.click(QStringLiteral("tabChannel"));
    shot("new");
    ui.key(Qt::Key_Escape);
    ui.click(QStringLiteral("nav-search"));
    ui.type(QStringLiteral("checklist"));
    Ui::settle(500);
    shot("search");
    ui.click(QStringLiteral("nav-settings"));
    shot("settings");
    if (QObject* flick = ui.wait(QStringLiteral("settingsFlick"))) {
        const qreal end = flick->property("contentHeight").toReal() - flick->property("height").toReal();
        flick->setProperty("contentY", end / 2);
        shot("settings2");
        flick->setProperty("contentY", end);
        shot("settings3");
        flick->setProperty("contentY", 0);
    }
    if (QObject* encryption = ui.wait(QStringLiteral("encryption"))) {
        const auto put = [&](const char* state, const QString& problem) {
            encryption->setProperty("status", QVariantMap{{QStringLiteral("state"), QString::fromLatin1(state)}, {QStringLiteral("problem"), problem}, {QStringLiteral("changes"), QVariantList()}});
        };
        put("unchecked", QStringLiteral("The server did not answer."));
        shot("unchecked");
        put("none", QString());
        encryption->setProperty("mode", QStringLiteral("first"));
        shot("first");
        encryption->setProperty("mode", QStringLiteral("notFirst"));
        shot("notfirst");
    }
    return 0;
}
