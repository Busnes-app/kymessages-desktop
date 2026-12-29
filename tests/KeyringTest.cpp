// What a person sees when the password store refuses while an account is taken off this device. The
// account is a saved one whose server does not answer. ctest gives each case its session bus.
#include "Keyring.h"
#include "Ui.h"

#include "libkychat.h"

#include <QJsonDocument>
#include <QJsonObject>
#include <QQuickStyle>
#include <QtQml/QQmlExtensionPlugin>

Q_IMPORT_QML_PLUGIN(com_kysecurity_chatPlugin)

class KeyringTest : public QObject
{
    Q_OBJECT

    QString m_bus;
    const QString m_stays = QStringLiteral("messages are still on this device"), m_again = QStringLiteral("Try again");

    static QByteArray account(const QString& token)
    {
        return QJsonDocument(QJsonObject{{QStringLiteral("origin"), QStringLiteral("https://127.0.0.1:1")},
                                 {QStringLiteral("token"), token},
                                 {QStringLiteral("account"), QJsonObject{{QStringLiteral("id"), QStringLiteral("sam")}, {QStringLiteral("username"), QStringLiteral("sam")}}},
                                 {QStringLiteral("key"), QString::fromLatin1(QByteArray(32, 'k').toBase64())}})
            .toJson(QJsonDocument::Compact);
    }
    static int files(const Ui& ui)
    {
        return int(QDir(ui.dir.filePath(QStringLiteral("data/accounts"))).entryList(QDir::Dirs | QDir::NoDotAndDotDot).size());
    }
    static QString text(const Ui& ui, const char* name)
    {
        const QQuickItem* item = ui.find(QString::fromLatin1(name));
        return item ? item->property("text").toString() : QString();
    }
    // The words are on screen now, whole, over the sign-in page, beside the way to try again.
    void seen(const Ui& ui, const char* name) const
    {
        const QString words = text(ui, name);
        QVERIFY2(words.contains(m_stays) && words.contains(m_again), qPrintable(words));
        const QQuickItem* item = ui.find(QString::fromLatin1(name));
        const QRectF at = item->mapRectToScene({0, 0, item->width(), item->height()});
        QVERIFY2(QRectF({0, 0}, ui.window->size()).contains(at), qPrintable(QStringLiteral("%1,%2 %3x%4").arg(at.x()).arg(at.y()).arg(at.width()).arg(at.height())));
        QVERIFY(ui.find(QStringLiteral("signInPage")));
        QCOMPARE(misfits(ui), QStringList());
    }
    // One picture for each case and window, where KY_TEST_SHOTS says.
    static void shot(const Ui& ui, const char* name)
    {
        const QString to = qEnvironmentVariable("KY_TEST_SHOTS");
        if (!to.isEmpty())
            QVERIFY(ui.window->grabWindow().save(QStringLiteral("%1/%2-%3.png").arg(to, QLatin1String(name), QLatin1String(QTest::currentDataTag()))));
    }
    // The person tries again once the store lets them, and nothing is left.
    static void remove(const Ui& ui, Keyring& keyring)
    {
        QTRY_VERIFY_WITH_TIMEOUT(!ui.find(QStringLiteral("toast")), 8000); // it may lie over the button
        keyring.refuse = false;
        QVERIFY(ui.click(QStringLiteral("forget")));
        QVERIFY(ui.click(QStringLiteral("confirmForget")));
        QTRY_VERIFY(!ui.core.state().contains(QStringLiteral("expired")));
        QTRY_VERIFY(!ui.find(QStringLiteral("forget")) && !ui.find(QStringLiteral("signInError")));
        QCOMPARE(files(ui), 0);
        QVERIFY(!keyring.secret.contains("\"token\"") && !keyring.secret.contains(QByteArray(32, 'k').toBase64()));
    }

private slots:
    void initTestCase()
    {
        m_bus = qEnvironmentVariable("DBUS_SESSION_BUS_ADDRESS");
        QVERIFY2(m_bus.startsWith(QLatin1String("unix:abstract=chat-test-")), "run this with ctest");
        // The core has the address once it answers. Nothing else here may use this bus: its answers
        // come from the thread that would wait for them.
        ky_stop();
        qputenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/bus");
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    void signOutRefused_data() { sizes(); }
    void signOutRefused()
    {
        QFETCH(QSize, size);
        Keyring keyring(m_bus);
        QVERIFY(keyring.ready());
        keyring.secret = account(QStringLiteral("a session token"));
        const QByteArray before = keyring.secret;
        Ui ui(size);
        QTRY_VERIFY(ui.core.state().value(QStringLiteral("signed_in")).toBool());
        QCOMPARE(files(ui), 1);
        keyring.refuse = true;
        QVERIFY(ui.click(QStringLiteral("nav-settings")));
        QVERIFY(ui.click(QStringLiteral("signOut")));
        QVERIFY(ui.click(QStringLiteral("confirmSignOut")));
        QTRY_VERIFY_WITH_TIMEOUT(ui.find(QStringLiteral("toast")), 20000);
        Ui::settle(400); // the page behind it has settled too
        seen(ui, "toast");
        shot(ui, "sign-out-refused");
        QVERIFY(ui.find(QStringLiteral("forget")));
        QVERIFY(!ui.core.state().value(QStringLiteral("signed_in")).toBool() && ui.core.state().contains(QStringLiteral("expired")));
        QVERIFY(keyring.refused > 0);
        QCOMPARE(keyring.secret, before);
        QCOMPARE(files(ui), 1);
        // The words go, and the way to try again stays.
        QTRY_VERIFY_WITH_TIMEOUT(!ui.find(QStringLiteral("toast")), 8000);
        QVERIFY(ui.find(QStringLiteral("forget")));
        shot(ui, "remove-old-account");
        remove(ui, keyring);
    }

    // The session ended just before the person confirmed: the page asks as Settings does, with nobody
    // waiting for the answer.
    void endedThenSignOut_data() { sizes(); }
    void endedThenSignOut()
    {
        QFETCH(QSize, size);
        Keyring keyring(m_bus);
        QVERIFY(keyring.ready());
        keyring.secret = account(QString());
        Ui ui(size);
        QTRY_VERIFY(ui.core.state().contains(QStringLiteral("expired")));
        keyring.refuse = true;
        ui.core.call(QStringLiteral("signOut"));
        QTRY_VERIFY_WITH_TIMEOUT(ui.find(QStringLiteral("toast")), 20000);
        Ui::settle(400);
        seen(ui, "toast");
        QVERIFY(ui.find(QStringLiteral("forget")));
        remove(ui, keyring);
    }

    // The session had ended, and the person removes the account on the sign-in page.
    void removeRefused_data() { sizes(); }
    void removeRefused()
    {
        QFETCH(QSize, size);
        Keyring keyring(m_bus);
        QVERIFY(keyring.ready());
        keyring.secret = account(QString());
        Ui ui(size);
        keyring.refuse = true;
        QVERIFY(ui.click(QStringLiteral("forget")));
        QVERIFY(ui.click(QStringLiteral("confirmForget")));
        QTRY_VERIFY_WITH_TIMEOUT(ui.find(QStringLiteral("signInError")), 20000);
        Ui::settle(400);
        seen(ui, "signInError");
        QVERIFY(ui.find(QStringLiteral("forget")) && ui.core.state().contains(QStringLiteral("expired")));
        remove(ui, keyring);
    }
};

QTEST_MAIN(KeyringTest)
#include "KeyringTest.moc"
