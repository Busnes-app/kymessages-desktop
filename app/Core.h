#pragma once

#include <QHash>
#include <QJSValue>
#include <QObject>
#include <QQmlEngine>
#include <QTimer>
#include <QVariantMap>

#include <chrono>

// The Go core (core/capi) for QML: calls go out as JSON, answers and events come back on this
// object's thread.
class Core : public QObject
{
    Q_OBJECT
    QML_ELEMENT
    QML_SINGLETON
    // The account as core/session.State has it.
    Q_PROPERTY(QVariantMap state READ state NOTIFY stateChanged)
    // name, operatorLine, eulaUrl, privacyUrl, version: from the brand the app was built for.
    Q_PROPERTY(QVariantMap brand READ brand CONSTANT)
    Q_PROPERTY(int unread READ unread NOTIFY unreadChanged)

public:
    Core(const QString& dataDir, QObject* parent = nullptr);
    ~Core() override;
    // QML takes the one that main() or a test made.
    static Core* create(QQmlEngine*, QJSEngine*);

    QVariantMap state() const { return m_state; }
    static QVariantMap brand();
    int unread() const { return m_unread; }

    // Makes a call. done(result, error) runs when it is answered; error is null or
    // {message, code}. Without done, an error is reported as an "error" event.
    Q_INVOKABLE void call(const QString& method, const QJSValue& args = {}, const QJSValue& done = {});
    // Copies text; it leaves the clipboard with the account, unless something else was copied since.
    // A secret leaves after secretLifetime too, and clipboard histories are asked not to keep it.
    Q_INVOKABLE void copy(const QString& text, bool secret = false);
    std::chrono::milliseconds secretLifetime = std::chrono::minutes(2);
    Q_INVOKABLE QString localFile(const QUrl& url) const { return url.toLocalFile(); }

signals:
    void stateChanged();
    void unreadChanged();
    // One of: rooms, messages {room}, crypto, error "text", ended "text", newMessages.
    void event(const QString& name, const QJSValue& data);

private:
    struct Waiting {
        QJSValue done;
        bool account; // answered from an account's data
    };
    void receive(qint64 id, const QByteArray& json);
    void dropCopied();
    void setState(const QVariantMap& state);
    QJSValue parse(const QJsonValue& value) const;

    static Core* s_instance;
    QVariantMap m_state;
    int m_unread = 0;
    qint64 m_lastId = 0;
    QHash<qint64, Waiting> m_waiting;
    QString m_copied;
    QTimer m_secretOver;
};
