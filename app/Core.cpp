#include "Core.h"

#include "libkychat.h"

#include <KLocalizedString>

#include <QClipboard>
#include <QGuiApplication>
#include <QJsonDocument>
#include <QJsonObject>
#include <QMimeData>
#include <QSysInfo>

Core* Core::s_instance = nullptr;

Core::Core(const QString& dataDir, QObject* parent)
    : QObject(parent)
{
    Q_ASSERT(!s_instance);
    s_instance = this;
    m_secretOver.setSingleShot(true);
    connect(&m_secretOver, &QTimer::timeout, this, &Core::dropCopied);
    const QJsonObject config{{QStringLiteral("app_id"), QStringLiteral(KY_APP_ID)},
                             {QStringLiteral("app_name"), QStringLiteral(KY_BRAND_NAME)},
                             {QStringLiteral("data_dir"), dataDir},
                             {QStringLiteral("device_name"), QSysInfo::machineHostName()}};
    QByteArray json = QJsonDocument(config).toJson(QJsonDocument::Compact);
    const auto callback = [](void* context, long long id, const char* text) {
        // Any thread: hand a copy to this object's own.
        auto* self = static_cast<Core*>(context);
        QMetaObject::invokeMethod(self, [self, id, copy = QByteArray(text)] { self->receive(id, copy); }, Qt::QueuedConnection);
    };
    if (ky_start(json.data(), callback, this) != 0)
        qFatal("the core did not start");
    m_state = {{QStringLiteral("hosted"), KY_BRAND_KROTRI != 0}, {QStringLiteral("signed_in"), false}};
}

Core::~Core()
{
    ky_stop(); // returns once no callback is running
    s_instance = nullptr;
}

Core* Core::create(QQmlEngine*, QJSEngine*)
{
    Q_ASSERT(s_instance);
    QJSEngine::setObjectOwnership(s_instance, QJSEngine::CppOwnership);
    return s_instance;
}

QVariantMap Core::brand()
{
    return {{QStringLiteral("name"), QStringLiteral(KY_BRAND_NAME)},
            {QStringLiteral("operatorLine"), QStringLiteral(KY_BRAND_OPERATOR_LINE)},
            {QStringLiteral("eulaUrl"), QStringLiteral(KY_BRAND_EULA_URL)},
            {QStringLiteral("privacyUrl"), QStringLiteral(KY_BRAND_PRIVACY_URL)},
            {QStringLiteral("version"), QStringLiteral(KY_VERSION)}};
}

// Which account a state is about.
static QString accountOf(const QVariantMap& state)
{
    if (!state.value(QStringLiteral("signed_in")).toBool())
        return {};
    return state.value(QStringLiteral("server")).toString() + QLatin1Char('\n')
        + state.value(QStringLiteral("account")).toMap().value(QStringLiteral("id")).toString();
}

void Core::call(const QString& method, const QJSValue& args, const QJSValue& done)
{
    const qint64 id = ++m_lastId;
    static const QStringList general{QStringLiteral("state"), QStringLiteral("restore"), QStringLiteral("demo"), QStringLiteral("signOut"),
        QStringLiteral("checkServer"), QStringLiteral("signIn"), QStringLiteral("mfa"), QStringLiteral("pair")};
    m_waiting.insert(id, {done, !general.contains(method)});
    QByteArray name = method.toUtf8();
    QByteArray json = "{}";
    if (args.isObject())
        json = QJsonDocument(QJsonObject::fromVariantMap(args.toVariant().toMap())).toJson(QJsonDocument::Compact);
    const bool running = ky_call(id, name.data(), json.data()) == 0;
    json.fill('\0'); // the core has its own copy, and it may hold a password
    if (!running) { // nobody else will answer
        const QJsonObject error{{QStringLiteral("message"), i18n("The app stopped working. Close it and open it again.")}, {QStringLiteral("code"), QString()}};
        QMetaObject::invokeMethod(this, [this, id, text = QJsonDocument(QJsonObject{{QStringLiteral("error"), error}}).toJson()] { receive(id, text); }, Qt::QueuedConnection);
    }
}

void Core::copy(const QString& text, bool secret)
{
    m_copied = text;
    auto* data = new QMimeData; // the clipboard owns it
    data->setText(text);
    if (secret)
        data->setData(QStringLiteral("x-kde-passwordManagerHint"), "secret");
    QGuiApplication::clipboard()->setMimeData(data);
    if (secret)
        m_secretOver.start(secretLifetime);
    else
        m_secretOver.stop();
}

void Core::dropCopied()
{
    m_secretOver.stop();
    QClipboard* clipboard = QGuiApplication::clipboard();
    if (!m_copied.isEmpty() && clipboard->text() == m_copied)
        clipboard->clear();
    m_copied.clear();
}

QJSValue Core::parse(const QJsonValue& value) const
{
    QJSEngine* engine = qjsEngine(this);
    if (!engine)
        return {};
    // Real JavaScript objects and arrays, not wrapped variants.
    const QJsonDocument doc(QJsonObject{{QStringLiteral("v"), value}});
    return engine->globalObject().property(QStringLiteral("JSON")).property(QStringLiteral("parse"))
        .call({QString::fromUtf8(doc.toJson(QJsonDocument::Compact))}).property(QStringLiteral("v"));
}

// Nothing of one account reaches the next: its unanswered calls are dropped, and the clipboard
// loses what was copied from it.
void Core::setState(const QVariantMap& state)
{
    const bool changed = accountOf(state) != accountOf(m_state);
    m_state = state;
    if (changed) {
        m_waiting.removeIf([](const auto& call) { return call.value().account; });
        dropCopied();
    }
    if (!m_state.value(QStringLiteral("signed_in")).toBool() && m_unread != 0) {
        m_unread = 0;
        emit unreadChanged();
    }
    emit stateChanged();
}

void Core::receive(qint64 id, const QByteArray& json)
{
    const QJsonObject answer = QJsonDocument::fromJson(json).object();
    if (id != 0) {
        if (!m_waiting.contains(id))
            return; // an answer for an account that is gone
        const QJSValue done = m_waiting.take(id).done;
        const QJsonValue error = answer.value(QStringLiteral("error"));
        if (done.isCallable()) {
            const QJSValue thrown = done.call({parse(answer.value(QStringLiteral("ok"))), error.isObject() ? parse(error) : QJSValue(QJSValue::NullValue)});
            if (thrown.isError())
                qWarning("%s:%d: %s", qPrintable(thrown.property(QStringLiteral("fileName")).toString()),
                         thrown.property(QStringLiteral("lineNumber")).toInt(), qPrintable(thrown.toString()));
        } else if (error.isObject()) {
            emit event(QStringLiteral("error"), parse(error.toObject().value(QStringLiteral("message"))));
        }
        return;
    }
    const QString name = answer.value(QStringLiteral("event")).toString();
    const QJsonValue data = answer.value(QStringLiteral("data"));
    if (name == QLatin1String("state")) {
        setState(data.toObject().toVariantMap());
    } else if (name == QLatin1String("unread")) {
        m_unread = data.toObject().value(QStringLiteral("count")).toInt();
        emit unreadChanged();
        if (data.toObject().value(QStringLiteral("new")).toBool())
            emit event(QStringLiteral("newMessages"), {});
    } else {
        emit event(name, parse(data));
    }
}
