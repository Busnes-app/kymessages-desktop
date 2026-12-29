#pragma once

#include <QDBusArgument>
#include <QDBusConnection>
#include <QDBusMessage>
#include <QDBusObjectPath>
#include <QDBusServer>
#include <QDBusVariant>
#include <QDBusVirtualObject>

// A session bus with one unlocked password store, which holds one secret and can refuse to change
// it: as much as the core asks of them.
class Keyring : public QDBusVirtualObject
{
public:
    QByteArray secret; // empty: none
    bool refuse = false;
    int refused = 0;

    explicit Keyring(const QString& address)
        : m_server(address)
    {
        connect(&m_server, &QDBusServer::newConnection, this, [this](QDBusConnection peer) {
            peer.registerVirtualObject(QStringLiteral("/"), this, QDBusConnection::SubPath);
            m_peers.append(peer);
        });
    }
    bool ready() const { return m_server.isConnected(); }
    QString introspect(const QString&) const override { return {}; }
    bool handleMessage(const QDBusMessage& message, const QDBusConnection& peer) override
    {
        const QString what = message.member();
        const QVariantList in = message.arguments();
        const auto path = [](const char* at) { return QDBusObjectPath(QStringLiteral("/org/freedesktop/secrets/") + QLatin1String(at)); };
        const QVariant noPrompt = QVariant::fromValue(QDBusObjectPath(QStringLiteral("/")));
        QVariantList answer;
        if (what == QLatin1String("Hello")) {
            answer = {QStringLiteral(":1.%1").arg(m_peers.size())};
        } else if (what == QLatin1String("Get")) { // the store's collections
            const QList<QDBusObjectPath> login{path("collection/login")};
            answer = {QVariant::fromValue(QDBusVariant(QVariant::fromValue(login)))};
        } else if (what == QLatin1String("Unlock")) {
            answer = {QVariant::fromValue(qdbus_cast<QList<QDBusObjectPath>>(in.value(0))), noPrompt};
        } else if (what == QLatin1String("OpenSession")) {
            answer = {QVariant::fromValue(QDBusVariant(QString())), QVariant::fromValue(path("session/s"))};
        } else if (what == QLatin1String("SearchItems")) {
            QList<QDBusObjectPath> found;
            if (!secret.isEmpty())
                found.append(path("collection/login/1"));
            answer = {QVariant::fromValue(found)};
        } else if (what == QLatin1String("GetSecret")) {
            QDBusArgument value;
            value.beginStructure();
            value << path("session/s") << QByteArray() << secret << QStringLiteral("text/plain; charset=utf-8");
            value.endStructure();
            answer = {QVariant::fromValue(value)};
        } else if (what == QLatin1String("CreateItem") || what == QLatin1String("Delete")) {
            if (refuse) {
                ++refused;
                return peer.send(message.createErrorReply(QStringLiteral("org.freedesktop.Secret.Error.IsLocked"), QStringLiteral("the store is locked")));
            }
            secret.clear();
            if (what == QLatin1String("CreateItem")) {
                const auto value = in.value(1).value<QDBusArgument>();
                QDBusObjectPath session;
                QByteArray parameters;
                value.beginStructure();
                value >> session >> parameters >> secret;
                value.endStructure();
                answer = {QVariant::fromValue(path("collection/login/1"))};
            }
            answer.append(noPrompt);
        } else if (what != QLatin1String("Close")) {
            return peer.send(message.createErrorReply(QStringLiteral("org.freedesktop.DBus.Error.UnknownMethod"), what));
        }
        return peer.send(message.createReply(answer));
    }

private:
    QDBusServer m_server;
    QList<QDBusConnection> m_peers;
};
