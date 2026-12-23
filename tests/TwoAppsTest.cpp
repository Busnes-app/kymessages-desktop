// KyMessages and Krotri Chat are two apps. Starts the built one, for real, in a home that already
// holds the other's files, on a session bus that writes down what it asks for.
#include "App.h"

#include <QDBusArgument>
#include <QDBusConnection>
#include <QDBusMessage>
#include <QDBusObjectPath>
#include <QDBusServer>
#include <QDBusVariant>
#include <QDBusVirtualObject>
#include <QDirIterator>
#include <QGuiApplication>
#include <QProcess>
#include <QStandardPaths>
#include <QTemporaryDir>
#include <QTest>

namespace {
const QString kyMessages = QStringLiteral("com.kysecurity.chat"), krotriChat = QStringLiteral("com.krotri.chat");
const QString mine = KY_BRAND_KROTRI ? krotriChat : kyMessages, other = KY_BRAND_KROTRI ? kyMessages : krotriChat;

// The session bus and an empty, unlocked password store: as much as the app asks of them.
class Bus : public QDBusVirtualObject
{
public:
    QStringList names, secrets;

    explicit Bus(const QString& dir)
        : m_server(QStringLiteral("unix:dir=") + dir)
    {
        connect(&m_server, &QDBusServer::newConnection, this, [this](QDBusConnection peer) {
            peer.registerVirtualObject(QStringLiteral("/"), this, QDBusConnection::SubPath);
            m_peers.append(peer);
        });
    }
    QString address() const { return m_server.address(); }
    QString introspect(const QString&) const override { return {}; }
    bool handleMessage(const QDBusMessage& message, const QDBusConnection& peer) override
    {
        const QString what = message.member();
        const QList<QDBusObjectPath> login{QDBusObjectPath(QStringLiteral("/org/freedesktop/secrets/collection/login"))};
        QVariantList answer;
        if (what == QLatin1String("Hello")) {
            answer = {QStringLiteral(":1.%1").arg(m_peers.size())};
        } else if (what == QLatin1String("RequestName")) {
            names.append(message.arguments().value(0).toString());
            answer = {1U};
        } else if (what == QLatin1String("NameHasOwner")) {
            answer = {false};
        } else if (what == QLatin1String("Get")) { // the password store's collections
            answer = {QVariant::fromValue(QDBusVariant(QVariant::fromValue(login)))};
        } else if (what == QLatin1String("Unlock")) {
            answer = {QVariant::fromValue(login), QVariant::fromValue(QDBusObjectPath(QStringLiteral("/")))};
        } else if (what == QLatin1String("SearchItems")) {
            secrets.append(qdbus_cast<QMap<QString, QString>>(message.arguments().value(0)).value(QStringLiteral("service")));
            answer = {QVariant::fromValue(QList<QDBusObjectPath>())};
        } else if (what == QLatin1String("GetNameOwner")) {
            return peer.send(message.createErrorReply(QStringLiteral("org.freedesktop.DBus.Error.NameHasNoOwner"), what));
        }
        return peer.send(message.createReply(answer));
    }

private:
    QDBusServer m_server;
    QList<QDBusConnection> m_peers;
};

// Every file under a folder with its bytes.
QMap<QString, QByteArray> contents(const QString& dir)
{
    QMap<QString, QByteArray> found;
    for (QDirIterator it(dir, QDir::Files | QDir::Hidden | QDir::System, QDirIterator::Subdirectories); it.hasNext();) {
        QFile file(it.next());
        found.insert(QDir(dir).relativeFilePath(file.fileName()), file.open(QIODevice::ReadOnly) ? file.readAll() : QByteArray());
    }
    return found;
}
} // namespace

class TwoAppsTest : public QObject
{
    Q_OBJECT

private slots:
    // Fixed from each app's first release: a change strands people's data and updates.
    void names()
    {
        QCOMPARE(QStringLiteral(KY_APP_ID), mine);
        QCOMPARE(QStringLiteral(KY_EXECUTABLE), KY_BRAND_KROTRI ? QStringLiteral("krotri-chat") : QStringLiteral("kymessages"));
        identify();
        QCOMPARE(QGuiApplication::desktopFileName(), mine);
        const auto place = [](QStandardPaths::StandardLocation at) { return QStandardPaths::writableLocation(at) + QLatin1Char('/'); };
        QCOMPARE(dataFolder(), place(QStandardPaths::GenericDataLocation) + mine);
        QCOMPARE(settingsFile(), place(QStandardPaths::GenericConfigLocation) + mine + QStringLiteral("/settings.ini"));
        QCOMPARE(place(QStandardPaths::CacheLocation), place(QStandardPaths::GenericCacheLocation) + mine + QStringLiteral("/chat/"));
    }

    void besideTheOther()
    {
        QTemporaryDir home;
        const QStringList folders{QStringLiteral(".local/share/"), QStringLiteral(".config/"), QStringLiteral(".cache/")};
        for (const QString& folder : folders) {
            const QString theirs = home.filePath(folder + other);
            QVERIFY(QDir().mkpath(theirs));
            QFile file(theirs + QStringLiteral("/settings.ini"));
            QVERIFY(file.open(QIODevice::WriteOnly) && file.write("[theme]\npair=theirs\n") > 0);
        }
        const auto before = contents(home.path());
        QCOMPARE(before.size(), folders.size());

        QTemporaryDir sockets;
        Bus bus(sockets.path());
        QProcess app;
        QProcessEnvironment env = QProcessEnvironment::systemEnvironment();
        for (const char* name : {"XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "QML_DISK_CACHE", "QML_DISABLE_DISK_CACHE"})
            env.remove(QLatin1String(name));
        env.insert(QStringLiteral("HOME"), home.path());
        env.insert(QStringLiteral("DBUS_SESSION_BUS_ADDRESS"), bus.address());
        app.setProcessEnvironment(env);
        app.setProcessChannelMode(QProcess::ForwardedChannels);
        app.start(QStringLiteral(KY_APP), QStringList());
        QVERIFY(app.waitForStarted());
        // It asks for its secret once its first page is there.
        QTRY_VERIFY_WITH_TIMEOUT(!bus.secrets.isEmpty(), 30000);
        QCOMPARE(app.state(), QProcess::Running);
        QCOMPARE(QSet<QString>(bus.secrets.cbegin(), bus.secrets.cend()), QSet<QString>{mine});
        QVERIFY2(bus.names.contains(mine), qPrintable(bus.names.join(QLatin1Char(' '))));
        for (const QString& name : std::as_const(bus.names)) // KDBusService may add its process ID
            QVERIFY2(name == mine || name.startsWith(mine + QLatin1Char('-')), qPrintable(name));
        app.kill();
        QVERIFY(app.waitForFinished());

        auto after = contents(home.path());
        for (auto it = before.cbegin(); it != before.cend(); ++it)
            QCOMPARE(after.take(it.key()), it.value());
        for (const QString& file : after.keys()) { // what is new is its own, and no compiled screens
            if (file.startsWith(QLatin1String(".cache/fontconfig/")))
                continue;
            QVERIFY2(std::any_of(folders.cbegin(), folders.cend(), [&](const QString& folder) { return file.startsWith(folder + mine + QLatin1Char('/')); }), qPrintable(file));
            QVERIFY2(!file.endsWith(QLatin1String(".qmlc")) && !file.endsWith(QLatin1String(".jsc")), qPrintable(file));
        }
    }
};

QTEST_GUILESS_MAIN(TwoAppsTest)
#include "TwoAppsTest.moc"
