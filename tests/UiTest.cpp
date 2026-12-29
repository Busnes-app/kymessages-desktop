#include "RowModel.h"
#include "Ui.h"

#include "libkychat.h"

#include <QClipboard>
#include <QJsonArray>
#include <QJsonDocument>
#include <QMetaProperty>
#include <QMimeData>
#include <QQuickStyle>
#include <QSignalSpy>
#include <QtQml/QQmlExtensionPlugin>

Q_IMPORT_QML_PLUGIN(com_kysecurity_chatPlugin)

class UiTest : public QObject
{
    Q_OBJECT

    static QVariantMap row(const QString& id, int n = 0) { return {{QStringLiteral("id"), id}, {QStringLiteral("n"), n}}; }

    // Finds what does not fit or is too small for a finger, among what can be seen.
    static QStringList misfits(const Ui& ui)
    {
        QStringList found;
        const QSize size = ui.window->size();
        for (const QQuickItem* item : ui.items()) {
            const QRectF at = item->mapRectToScene({0, 0, item->width(), item->height()});
            if (at.bottom() <= 0 || at.top() >= size.height())
                continue; // scrolled away
            const QString what = QStringLiteral("%1 \"%2\" %3x%4 at %5,%6").arg(QString::fromLatin1(item->metaObject()->className()),
                item->objectName() + item->property("text").toString().left(40)).arg(at.width()).arg(at.height()).arg(at.x()).arg(at.y());
            if (at.width() > 0 && at.height() > 0 && (at.left() < -3 || at.right() > size.width() + 3))
                found << QStringLiteral("outside: ") + what;
            if (item->property("gesture").isValid())
                continue;
            if (item->metaObject()->indexOfSignal("clicked()") >= 0 && item->inherits("QQuickItem") && item->property("label").isValid()
                && (at.width() < 43.5 || at.height() < 43.5))
                found << QStringLiteral("small: ") + what;
            // Words are cut only where the text says so with an ellipsis.
            if (item->property("contentWidth").isValid() && item->property("elide").toInt() == Qt::ElideNone
                && item->property("contentWidth").toReal() > item->width() + 1.5)
                found << QStringLiteral("cut: ") + what;
        }
        return found;
    }
    static void sizes()
    {
        QTest::addColumn<QSize>("size");
        QTest::newRow("phone") << QSize(360, 720);
        QTest::newRow("landscape") << QSize(720, 360);
        QTest::newRow("tablet") << QSize(700, 900);
        QTest::newRow("desktop") << QSize(1280, 800);
    }

    // Where a word is held, seen or not: the texts, values and rows of everything in the window.
    static QStringList holding(const Ui& ui, const QString& word)
    {
        QList<QObject*> all{ui.window};
        QSet<QObject*> seen;
        QStringList found;
        while (!all.isEmpty()) {
            QObject* object = all.takeLast();
            if (!object || seen.contains(object))
                continue;
            seen.insert(object);
            all += object->children();
            if (const auto* item = qobject_cast<QQuickItem*>(object)) {
                for (QQuickItem* child : item->childItems())
                    all += child;
            }
            const auto check = [&](const QString& where, QVariant value) {
                if (value.metaType() == QMetaType::fromType<QObject*>() || value.canConvert<QObject*>()) {
                    // Popups and models hang on properties, not on parents.
                    all += value.value<QObject*>();
                    return;
                }
                if (value.metaType() == QMetaType::fromType<QJSValue>())
                    value = value.value<QJSValue>().toVariant();
                const QString text = value.canConvert<QString>() ? value.toString()
                    : QString::fromUtf8(QJsonDocument(QJsonArray{QJsonValue::fromVariant(value)}).toJson());
                if (text.contains(word))
                    found << QString::fromLatin1(object->metaObject()->className()) + QLatin1Char('.') + where + QStringLiteral(": ") + text.left(80);
            };
            for (int i = 0; i < object->metaObject()->propertyCount(); ++i) {
                const QMetaProperty property = object->metaObject()->property(i);
                check(QString::fromLatin1(property.name()), property.read(object));
            }
            if (const auto* model = qobject_cast<RowModel*>(object)) {
                for (int i = 0; i < model->rowCount(); ++i)
                    check(QStringLiteral("row"), model->data(model->index(i), Qt::UserRole));
            }
        }
        return found;
    }

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void rowModelKeepsRows()
    {
        RowModel model;
        QSignalSpy inserted(&model, &QAbstractItemModel::rowsInserted), removed(&model, &QAbstractItemModel::rowsRemoved),
            moved(&model, &QAbstractItemModel::rowsMoved), changed(&model, &QAbstractItemModel::dataChanged);
        model.setRows({row("a"), row("b"), row("c")});
        model.setRows({row("d"), row("c"), row("a", 1)});
        QStringList ids;
        for (int i = 0; i < model.rowCount(); ++i)
            ids << model.data(model.index(i), Qt::UserRole).toMap().value(QStringLiteral("id")).toString();
        QCOMPARE(ids, QStringList({"d", "c", "a"}));
        QCOMPARE(inserted.count(), 4);
        QCOMPARE(removed.count(), 1);
        QCOMPARE(moved.count(), 1);
        QCOMPARE(changed.count(), 1);
        QCOMPARE(model.find(QStringLiteral("a")), 2);
        QCOMPARE(model.find(QStringLiteral("x")), -1);
    }

    void themeFollowsTheBrand()
    {
        const QString own = KY_BRAND_KROTRI ? QStringLiteral("heather-pair") : QStringLiteral("busnes-pair");
        QCOMPARE(AppTheme::pairs().size(), 6);
        QCOMPARE(AppTheme::defaultPairId(), own);
        for (const char* retired : {"", "ocean", "ocean-pair", "Ky Dark", KY_BRAND_KROTRI ? "busnes-pair" : "heather-pair"})
            QCOMPARE(AppTheme::selectionFor(QString::fromLatin1(retired)), (AppTheme::Selection{own, AppTheme::Mode::System}));
        QTemporaryDir dir;
        const QString file = dir.filePath(QStringLiteral("s.ini"));
        {
            Theme theme(file);
            theme.setPair(QStringLiteral("nord-pair"));
            theme.setMode(QStringLiteral("dark"));
        }
        Theme again(file);
        QCOMPARE(again.pairId(), QStringLiteral("nord-pair"));
        QCOMPARE(again.mode(), QStringLiteral("dark"));
        QCOMPARE(again.property("bg").value<QColor>(), QColor(0x2e, 0x34, 0x40));
    }

    void signInPage_data() { sizes(); }
    void signInPage()
    {
        QFETCH(QSize, size);
        Ui ui(size);
        QVERIFY(ui.wait(QStringLiteral("tryDemo")));
        QCOMPARE(misfits(ui), QStringList());
#if KY_BRAND_KROTRI
        // Krotri Account comes first and says what does not work. A server is asked for only on request.
        QVERIFY(!ui.find(QStringLiteral("server")));
        QVERIFY(ui.find(QStringLiteral("hostedSignIn")));
        QVERIFY(!ui.find(QStringLiteral("hostedSignIn"))->isEnabled());
        const QQuickItem* eula = ui.find(QStringLiteral("eula"));
        const QQuickItem* line = ui.find(QStringLiteral("operatorLine"));
        QVERIFY(eula && ui.find(QStringLiteral("privacy")) && line);
        QCOMPARE(eula->property("url").toString(), QStringLiteral("https://krotri.com/eula.html"));
        QCOMPARE(line->mapToScene({0, 0}).y(), eula->mapToScene({0, eula->height()}).y());
        QVERIFY(ui.click(QStringLiteral("useSelfHosted")));
        QVERIFY(ui.find(QStringLiteral("server")) && !ui.find(QStringLiteral("hostedSignIn")));
        QCOMPARE(misfits(ui), QStringList());
        // A Krotri address goes no further than this page.
        ui.type(QStringLiteral("Chat.Krotri.app."));
        QVERIFY(ui.click(QStringLiteral("continue")));
        QVERIFY(ui.wait(QStringLiteral("signInError")));
        QVERIFY(ui.shows(QStringLiteral("Never enter your Krotri password here")));
        QVERIFY(ui.find(QStringLiteral("server")) && !ui.find(QStringLiteral("password")));
        QCOMPARE(misfits(ui), QStringList());
        QVERIFY(ui.click(QStringLiteral("usePairing")));
        QCOMPARE(misfits(ui), QStringList());
        QVERIFY(ui.click(QStringLiteral("backToServer")));
        QVERIFY(ui.click(QStringLiteral("backToStart")));
        QVERIFY(ui.find(QStringLiteral("hostedSignIn")) && !ui.find(QStringLiteral("signInError")));
#else
        QVERIFY(ui.find(QStringLiteral("server")));
        QVERIFY(!ui.find(QStringLiteral("hostedSignIn")) && !ui.find(QStringLiteral("eula")));
        QVERIFY(ui.click(QStringLiteral("usePairing")));
        QCOMPARE(misfits(ui), QStringList());
#endif
        QCOMPARE(ui.find(QStringLiteral("operatorLine"))->property("text").toString(), QStringLiteral(KY_BRAND_OPERATOR_LINE));
    }

    // An account that ended and still has its messages here can be removed, and a failure is shown.
    void removingAnAccountThatEnded_data() { sizes(); }
    void removingAnAccountThatEnded()
    {
        QFETCH(QSize, size);
        Ui ui(size);
        QObject* page = ui.wait(QStringLiteral("signInPage"));
        QVERIFY(page && page->setProperty("step", QStringLiteral("server")));
        QVERIFY(ui.wait(QStringLiteral("server")) && !ui.find(QStringLiteral("forget")));
        page->setProperty("ended", true);
        QVERIFY(ui.wait(QStringLiteral("forget")));
        QCOMPARE(misfits(ui), QStringList());
        QVERIFY(ui.click(QStringLiteral("forget")));
        QVERIFY(ui.wait(QStringLiteral("confirmForget")));
        QCOMPARE(misfits(ui), QStringList());
        QVERIFY(ui.click(QStringLiteral("confirmForget")));
        QVERIFY(ui.wait(QStringLiteral("signInError"))); // the core has no such account here
        QTRY_VERIFY(!page->property("busy").toBool());
        QVERIFY(ui.find(QStringLiteral("forget")) && !ui.find(QStringLiteral("confirmForget")));
        QCOMPARE(misfits(ui), QStringList());
    }

    void everyPageFits_data() { sizes(); }
    void everyPageFits()
    {
        QFETCH(QSize, size);
        Ui ui(size);
        QVERIFY(ui.click(QStringLiteral("tryDemo")));
        QVERIFY(ui.wait(QStringLiteral("room-general")));
        QVERIFY(ui.find(QStringLiteral("strip")));
        QCOMPARE(misfits(ui), QStringList());
        QVERIFY(ui.click(QStringLiteral("newChat")));
        QVERIFY(ui.wait(QStringLiteral("person-maya")));
        QCOMPARE(misfits(ui), QStringList());
        QVERIFY(ui.click(QStringLiteral("tabChannel")));
        QCOMPARE(misfits(ui), QStringList());
        ui.key(Qt::Key_Escape);
        QVERIFY(ui.click(QStringLiteral("room-general")));
        QVERIFY(ui.wait(QStringLiteral("messageMenu")));
        QCOMPARE(misfits(ui), QStringList());
        QVERIFY(ui.click(QStringLiteral("messageMenu")));
        QVERIFY(ui.wait(QStringLiteral("actReply")));
        QCOMPARE(misfits(ui), QStringList());
        ui.key(Qt::Key_Escape);
        QVERIFY(ui.click(QStringLiteral("verifyKeys")));
        QVERIFY(ui.wait(QStringLiteral("safetyNumber")));
        QCOMPARE(misfits(ui), QStringList());
        ui.key(Qt::Key_Escape);
        if (size.width() < 600)
            QVERIFY(!ui.find(QStringLiteral("nav-settings"))); // the chat has the whole window
        if (size.width() < 840)
            QVERIFY(ui.click(QStringLiteral("back")));
        QVERIFY(ui.click(QStringLiteral("nav-search")));
        QCOMPARE(misfits(ui), QStringList());
        QVERIFY(ui.click(QStringLiteral("nav-settings")));
        QObject* flick = ui.wait(QStringLiteral("settingsFlick"));
        QVERIFY(flick);
        const qreal end = flick->property("contentHeight").toReal() - flick->property("height").toReal();
        for (qreal y = 0; y < end; y += size.height() / 2.0) {
            flick->setProperty("contentY", y);
            QCOMPARE(misfits(ui), QStringList());
        }
    }

    void chatting()
    {
        Ui ui;
        QVERIFY(ui.click(QStringLiteral("tryDemo")));
        QVERIFY(ui.click(QStringLiteral("room-general")));
        QVERIFY(ui.shows(QStringLiteral("The release checklist is green")));
        QTRY_COMPARE(ui.core.unread(), 1); // the two in this chat were read

        QVERIFY(ui.click(QStringLiteral("composer")));
        ui.type(QStringLiteral("first line"));
        ui.key(Qt::Key_Return, Qt::ShiftModifier);
        ui.type(QStringLiteral("second <b>line</b>"));
        ui.key(Qt::Key_Return);
        QVERIFY(ui.shows(QStringLiteral("first line\nsecond <b>line</b>")));
        QTRY_COMPARE(ui.find(QStringLiteral("composer"))->property("text").toString(), QString());

    }

    // Reactions and replies take room under a message only when there are some.
    void bubblesFitTheirContent()
    {
        Ui ui;
        QVERIFY(ui.click(QStringLiteral("tryDemo")) && ui.click(QStringLiteral("room-general")) && ui.click(QStringLiteral("composer")));
        ui.type(QStringLiteral("ok"));
        ui.key(Qt::Key_Return);
        const QObject* page = ui.wait(QStringLiteral("conversation"));
        const auto last = [page] { return page->property("messages").value<QJSValue>().toVariant().toList().value(3).toMap(); };
        QTRY_COMPARE(last().value(QStringLiteral("body")).toString(), QStringLiteral("ok"));
        const QString id = last().value(QStringLiteral("id")).toString();
        const QQuickItem* bubble = ui.wait(QStringLiteral("bubble-") + id);
        QVERIFY(bubble);
        QVERIFY2(bubble->width() < 110, qPrintable(QString::number(bubble->width())));
        const QQuickItem* column = bubble->parentItem()->parentItem();
        const auto chips = [column]() -> QQuickItem* {
            for (QQuickItem* child : column->childItems()) {
                if (child->objectName() == QStringLiteral("chips"))
                    return child;
            }
            return nullptr;
        };
        QVERIFY(chips() && !chips()->isVisible());
        const qreal bare = column->height();
        QJSValue args = ui.engine.newObject();
        args.setProperty(QStringLiteral("room"), page->property("shownRoom").toString());
        args.setProperty(QStringLiteral("message"), id);
        args.setProperty(QStringLiteral("emoji"), QStringLiteral("👍"));
        args.setProperty(QStringLiteral("on"), true);
        ui.core.call(QStringLiteral("react"), args);
        QTRY_VERIFY(chips()->isVisible());
        QVERIFY(column->height() >= bare + 44);
    }

    // In a chat longer than the window: read marks and following only at the newest message.
    void readingALongChat()
    {
        Ui ui;
        QVERIFY(ui.click(QStringLiteral("tryDemo")) && ui.click(QStringLiteral("room-general")));
        QObject* page = ui.wait(QStringLiteral("conversation"));
        QVERIFY(page);
        const QString room = page->property("shownRoom").toString();
        // Sent past this page, so to it they come from elsewhere.
        const auto arrive = [&](const QString& text) {
            QJSValue args = ui.engine.newObject();
            args.setProperty(QStringLiteral("room"), room);
            args.setProperty(QStringLiteral("text"), text);
            ui.core.call(QStringLiteral("send"), args);
        };
        const auto count = [&page] { return page->property("messages").value<QJSValue>().property(QStringLiteral("length")).toInt(); };
        const auto id = [&page](int at) { return page->property("messages").value<QJSValue>().property(at).property(QStringLiteral("id")).toString(); };
        const auto synced = [&page] { return page->property("synced").toInt(); };
        // The core counts a message it sent as fetched only after its next sync, and has no news then.
        const auto fetched = [&](int all) {
            return QTest::qWaitFor([&] { QMetaObject::invokeMethod(page, "load"); Ui::settle(); return synced() == all; }, 5000);
        };
        const auto marked = [&page] { return page->property("marked").toInt(); };
        QQuickItem* list = ui.find(QStringLiteral("messageList"));
        const auto top = [&](int at) { // of a message in the window, or -1 when it cannot be seen
            const QQuickItem* bubble = ui.find(QStringLiteral("bubble-") + id(at));
            const qreal y = bubble ? bubble->mapToItem(list, {0, 0}).y() : -1;
            return bubble && y >= 0 && y + bubble->height() <= list->height() ? y : -1;
        };
        // Notch by notch: of several in the same instant, Qt scrolls by one only.
        const auto wheel = [&](int turn, const auto& there) {
            for (int notch = 0; notch < 60; ++notch) {
                QTest::wheelEvent(ui.window, list->mapToScene({list->width() / 2, list->height() / 2}), {0, turn});
                if (!QTest::qWaitFor([&] { return !list->property("moving").toBool(); }, 5000))
                    return false;
                if (there())
                    return true;
            }
            return false;
        };
        // The list holds the reader's place until new bubbles have their height, then lets go.
        const auto letGo = [&] { return QTest::qWaitFor([&] { return !list->property("held").value<QQuickItem*>(); }, 5000); };
        // Qt lays the window out later.
        const auto resized = [&](int height) {
            const qreal want = list->height() + height - ui.window->height();
            ui.window->resize(1280, height);
            const bool done = QTest::qWaitFor([&] { return qFuzzyCompare(list->height(), want); }, 5000);
            QCoreApplication::processEvents(); // and what the list put off until then
            return done;
        };
        for (int i = 1; i <= 40; ++i)
            arrive(QStringLiteral("message number %1").arg(i));
        QTRY_COMPARE_WITH_TIMEOUT(count(), 43, 20000);
        QVERIFY(fetched(43));
        QTRY_VERIFY(list->property("contentHeight").toReal() > 2 * list->height());
        QTRY_VERIFY(top(42) >= 0 && top(0) < 0); // it followed
        // Opened again, it starts at the newest.
        QVERIFY(ui.click(QStringLiteral("room-product-design")) && ui.click(QStringLiteral("room-general")));
        page = ui.wait(QStringLiteral("conversation"));
        list = ui.find(QStringLiteral("messageList"));
        QTRY_COMPARE(count(), 43);
        QTRY_VERIFY(top(42) >= 0);
        QVERIFY(top(0) < 0);

        // The account sent these, so it has read them. Tell the page that nothing was read yet.
        ui.engine.evaluate(QStringLiteral("(page => { page.room = Object.assign({}, page.room, { last_read_seq: 0 }) })")).call({ui.engine.newQObject(page)});
        QQmlEngine::setObjectOwnership(page, QQmlEngine::CppOwnership);
        QMetaObject::invokeMethod(page, "markRead");
        QCOMPARE(marked(), 43);

        // Just above the newest message, and far from it.
        int all = 43;
        for (const bool far : {false, true}) {
            const qreal from = list->property("contentY").toReal();
            QVERIFY(wheel(120, [&] { return !far || from - list->property("contentY").toReal() > list->height(); }));
            QVERIFY(top(all - 1) < 0);
            int reading = all - 1;
            while (reading > 0 && top(reading) < 0)
                --reading;
            QVERIFY(reading > 0);
            const qreal place = top(reading);
            arrive(QStringLiteral("a late one"));
            ++all;
            QTRY_COMPARE(count(), all);
            QVERIFY(fetched(all));
            QVERIFY(letGo());
            QCOMPARE(marked(), 43); // not seen, so not read
            QVERIFY2(qAbs(top(reading) - place) < 1.5, // and nothing moved
                qPrintable(QStringLiteral("%1: message %2 went from %3 to %4").arg(far ? QStringLiteral("far") : QStringLiteral("near")).arg(reading).arg(place).arg(top(reading))));
            QVERIFY(resized(600)); // nor does a keyboard take the reader away
            QVERIFY(top(all - 1) < 0);
            QCOMPARE(marked(), 43);
            QVERIFY(resized(800));
        }
        QVERIFY(wheel(-120, [&] { return list->property("atYEnd").toBool(); }));
        QVERIFY(top(44) >= 0);
        QTRY_COMPARE(marked(), 45);
        arrive(QStringLiteral("the last one"));
        QTRY_COMPARE(count(), 46);
        QTRY_VERIFY(top(45) >= 0);
        QVERIFY(fetched(46));
        QTRY_COMPARE(marked(), 46);
    }

    // Enter in a field does no more than its button would.
    void enterAsksLikeTheButton()
    {
        Ui ui;
        QObject* page = ui.wait(QStringLiteral("signInPage"));
        QVERIFY(page);
        const QString kept = QStringLiteral("kept"); // each request clears the error first
        for (const auto& [step, field] : {std::pair{"server", "server"}, {"password", "password"}, {"code", "code"}, {"pair", "pairing"}}) {
            page->setProperty("step", QString::fromLatin1(step));
            QVERIFY(ui.click(QString::fromLatin1(field)));
            for (const bool busy : {false, true}) {
                if (busy)
                    ui.type(QStringLiteral("127.0.0.1:1"));
                page->setProperty("busy", busy);
                page->setProperty("error", kept);
                ui.key(Qt::Key_Return);
                QVERIFY2(page->property("error").toString() == kept, step);
                page->setProperty("busy", false);
            }
        }
        page->setProperty("step", KY_BRAND_KROTRI ? QStringLiteral("start") : QStringLiteral("server"));
        QVERIFY(ui.click(QStringLiteral("tryDemo")) && ui.click(QStringLiteral("nav-search")));
        ui.type(QStringLiteral("crisp"));
        ui.key(Qt::Key_Return);
        QObject* search = ui.wait(QStringLiteral("searchPane"));
        QTRY_VERIFY(search->property("searched").toBool());
        Ui::settle(400);
        search->setProperty("searched", false); // each answer sets it
        ui.key(Qt::Key_Return);
        Ui::settle(400);
        QVERIFY(!search->property("searched").toBool());
    }

    // A call is answered even when there is no core left to do it.
    void aStoppedCoreStillAnswers()
    {
        Ui ui;
        QJSValue got = ui.engine.newObject();
        const QJSValue done = ui.engine.evaluate(QStringLiteral("(got => (_, failure) => { got.message = failure.message })")).call({got});
        ky_stop();
        ui.core.call(QStringLiteral("rooms"), {}, done);
        QTRY_VERIFY(got.hasProperty(QStringLiteral("message")));
        QVERIFY(!got.property(QStringLiteral("message")).toString().isEmpty());
    }

    void messageActions()
    {
        Ui ui;
        QVERIFY(ui.click(QStringLiteral("tryDemo")));
        QVERIFY(ui.click(QStringLiteral("room-Alex Rivera")));
        QVERIFY(ui.shows(QStringLiteral("All of these sample chats")));
        const auto menu = [&ui](const QString& act) { return ui.click(QStringLiteral("messageMenu")) && ui.click(act); };
        QVERIFY(menu(QStringLiteral("quick-🎉")));
        QVERIFY(ui.wait(QStringLiteral("reaction-🎉")));
        QVERIFY(ui.click(QStringLiteral("reaction-🎉")));
        QTRY_VERIFY(!ui.find(QStringLiteral("reaction-🎉")));

        QVERIFY(menu(QStringLiteral("actReply")));
        QVERIFY(ui.shows(QStringLiteral("Replying to Alex Rivera")));
        ui.type(QStringLiteral("a reply"));
        QVERIFY(ui.click(QStringLiteral("send")));
        QVERIFY(ui.shows(QStringLiteral("1 reply")));

        // The user's own message, now alone in the thread with the first.
        QObject* conversation = ui.find(QStringLiteral("conversation"));
        const auto mine = [&] {
            const QVariantList all = conversation->property("messages").value<QJSValue>().toVariant().toList();
            return all.constLast().toMap();
        };
        QTRY_COMPARE(mine().value(QStringLiteral("body")).toString(), QStringLiteral("a reply"));
        QVERIFY(!mine().value(QStringLiteral("reply_to")).toString().isEmpty());
        QMetaObject::invokeMethod(conversation, "openThread", Q_ARG(QVariant, mine().value(QStringLiteral("id"))));
        QTRY_COMPARE(ui.find(QStringLiteral("roomTitle"))->property("text").toString(), QStringLiteral("Thread"));
        QVERIFY(ui.click(QStringLiteral("back")));
        QTRY_COMPARE(ui.find(QStringLiteral("roomTitle"))->property("text").toString(), QStringLiteral("Alex Rivera"));

        QVariantMap message = mine();
        message.insert(QStringLiteral("mine"), true);
        QMetaObject::invokeMethod(conversation, "act", Q_ARG(QVariant, QStringLiteral("edit")), Q_ARG(QVariant, message));
        Ui::settle();
        QCOMPARE(ui.find(QStringLiteral("composer"))->property("text").toString(), QStringLiteral("a reply"));
        ui.type(QStringLiteral(", edited"));
        QVERIFY(ui.click(QStringLiteral("send")));
        QVERIFY(ui.shows(QStringLiteral("a reply, edited")));

        // Begun from another version than the message has now: the user sees what it reads and decides.
        QTRY_COMPARE(mine().value(QStringLiteral("body")).toString(), QStringLiteral("a reply, edited"));
        message = mine();
        message.insert(QStringLiteral("mine"), true);
        message.insert(QStringLiteral("edited"), 5);
        QMetaObject::invokeMethod(conversation, "act", Q_ARG(QVariant, QStringLiteral("edit")), Q_ARG(QVariant, message));
        Ui::settle();
        ui.type(QStringLiteral(" twice"));
        QVERIFY(ui.click(QStringLiteral("send")));
        QQuickItem* conflict = ui.wait(QStringLiteral("editConflict"));
        QVERIFY(conflict);
        QVERIFY(conflict->property("text").toString().contains(QStringLiteral("It now reads:\na reply, edited\n")));
        QCOMPARE(ui.find(QStringLiteral("composer"))->property("text").toString(), QStringLiteral("a reply, edited twice"));
        QCOMPARE(mine().value(QStringLiteral("body")).toString(), QStringLiteral("a reply, edited"));
        QCOMPARE(misfits(ui), QStringList());
        QVERIFY(ui.click(QStringLiteral("send")));
        QTRY_COMPARE(mine().value(QStringLiteral("body")).toString(), QStringLiteral("a reply, edited twice"));
        QTRY_VERIFY(!ui.find(QStringLiteral("editConflict")));
        QCOMPARE(ui.find(QStringLiteral("composer"))->property("text").toString(), QString());
    }

    // What a check that failed, and one still under way, leave on screen.
    void whatCouldNotBeChecked()
    {
        Ui ui({360, 720});
        QVERIFY(ui.click(QStringLiteral("tryDemo")));
        QVERIFY(ui.click(QStringLiteral("nav-settings")));
        QObject* encryption = ui.wait(QStringLiteral("encryption"));
        QVERIFY(encryption);
        const auto put = [&](const QString& state, const QString& problem) {
            encryption->setProperty("status", QVariantMap{{QStringLiteral("state"), state}, {QStringLiteral("problem"), problem},
                {QStringLiteral("changes"), QVariantList()}, {QStringLiteral("device_id"), QStringLiteral("d")}, {QStringLiteral("reregistered"), false}});
        };
        const auto state = [&] { return encryption->property("status").value<QJSValue>().property(QStringLiteral("state")).toString(); };
        QTRY_COMPARE(state(), QStringLiteral("verified"));
        put(QStringLiteral("unchecked"), QStringLiteral("no answer"));
        QVERIFY(ui.wait(QStringLiteral("cryptoProblem")));
        QVERIFY(ui.wait(QStringLiteral("checkAgain")));
        QCOMPARE(misfits(ui), QStringList());
        QMetaObject::invokeMethod(encryption, "load");
        QCOMPARE(state(), QString()); // no earlier answer while the new one is under way
        QTRY_COMPARE(state(), QStringLiteral("verified"));
        QVERIFY(!ui.find(QStringLiteral("checkAgain")));

        QVERIFY(ui.click(QStringLiteral("nav-chats")));
        QVERIFY(ui.click(QStringLiteral("room-Maya Chen")));
        QVERIFY(ui.click(QStringLiteral("verifyKeys")));
        QVERIFY(ui.wait(QStringLiteral("markVerified")));
        QObject* sheet = nullptr;
        for (QObject* o : ui.window->findChildren<QObject*>())
            if (o->objectName() == QStringLiteral("verifySheet")) sheet = o;
        QVERIFY(sheet);
        const QVariantMap key{{QStringLiteral("safety_number"), QStringLiteral("12345")}, {QStringLiteral("fingerprint"), QStringLiteral("f")},
            {QStringLiteral("verified"), false}, {QStringLiteral("checked"), false}};
        sheet->setProperty("people", QVariantList{QVariantMap{{QStringLiteral("id"), QStringLiteral("maya")}, {QStringLiteral("name"), QStringLiteral("Maya Chen")}, {QStringLiteral("key"), key}}});
        QVERIFY(ui.shows(QStringLiteral("Maya Chen's key could not be checked right now. Try again later.")));
        QVERIFY(!ui.find(QStringLiteral("markVerified")));
    }

    void files()
    {
        Ui ui;
        QVERIFY(ui.click(QStringLiteral("tryDemo")));
        QVERIFY(ui.click(QStringLiteral("room-Maya Chen")));
        QObject* conversation = ui.wait(QStringLiteral("conversation"));
        QVERIFY(conversation);
        const QString path = ui.dir.filePath(QStringLiteral("notes #1.txt"));
        QFile file(path);
        QVERIFY(file.open(QIODevice::WriteOnly) && file.write("hello") == 5);
        file.close();
        QMetaObject::invokeMethod(conversation, "attach", Q_ARG(QVariant, QVariantList({QUrl::fromLocalFile(path)})));
        QVERIFY(ui.shows(QStringLiteral("notes #1.txt")));
        QVERIFY(ui.click(QStringLiteral("send")));
        QVERIFY(ui.wait(QStringLiteral("file-notes #1.txt")));
    }

    void search()
    {
        Ui ui({360, 720});
        QVERIFY(ui.click(QStringLiteral("tryDemo")));
        QVERIFY(ui.click(QStringLiteral("nav-search")));
        ui.type(QStringLiteral("crisp"));
        QVERIFY(ui.shows(QStringLiteral("Looks crisp!")));
        const QQuickItem* hits = ui.find(QStringLiteral("hits"));
        QTest::mouseClick(ui.window, Qt::LeftButton, {}, hits->mapToScene({100, 30}).toPoint());
        QVERIFY(ui.wait(QStringLiteral("messageList")));
        QCOMPARE(ui.find(QStringLiteral("roomTitle"))->property("text").toString(), QStringLiteral("product-design"));
    }

    void verifyingAContact()
    {
        Ui ui({360, 720});
        QVERIFY(ui.click(QStringLiteral("tryDemo")));
        QVERIFY(ui.click(QStringLiteral("room-Maya Chen")));
        QVERIFY(ui.click(QStringLiteral("verifyKeys")));
        QVERIFY(ui.click(QStringLiteral("markVerified")));
        QVERIFY(ui.shows(QStringLiteral("You verified Maya Chen's key.")));
    }

    void newChannel()
    {
        Ui ui;
        QVERIFY(ui.click(QStringLiteral("tryDemo")));
        QVERIFY(ui.click(QStringLiteral("newChat")));
        QVERIFY(ui.click(QStringLiteral("tabChannel")));
        QVERIFY(ui.click(QStringLiteral("channelName")));
        ui.type(QStringLiteral("launch"));
        QVERIFY(ui.click(QStringLiteral("person-jordan")));
        QVERIFY(ui.click(QStringLiteral("createChannel")));
        QTRY_VERIFY(ui.find(QStringLiteral("roomTitle")));
        QCOMPARE(ui.find(QStringLiteral("roomTitle"))->property("text").toString(), QStringLiteral("launch"));
    }

    // An on-screen keyboard takes the lower part of the window away.
    void keyboardKeepsTheFieldInSight()
    {
        Ui ui({360, 720});
        const auto inSight = [&ui] {
            const QQuickItem* item = ui.window->activeFocusItem();
            const QRectF at = item->mapRectToScene({0, 0, item->width(), item->height()});
            return at.top() >= 0 && at.bottom() <= ui.window->height();
        };
#if !KY_BRAND_KROTRI
        QVERIFY(ui.click(QStringLiteral("server")));
        ui.window->resize(360, 330);
        QTRY_VERIFY(inSight());
        ui.window->resize(360, 720);
#endif
        QVERIFY(ui.click(QStringLiteral("tryDemo")));
        QVERIFY(ui.click(QStringLiteral("room-general")));
        QVERIFY(ui.click(QStringLiteral("composer")));
        ui.window->resize(360, 330);
        QTRY_VERIFY(inSight());
        QVERIFY(ui.find(QStringLiteral("send")));
        QTRY_VERIFY(ui.find(QStringLiteral("messageList"))->property("atYEnd").toBool()); // still at the newest
    }

    // Signing in to a real server and using it; scripts/test-server.sh provides one, over https for
    // the Krotri build.
    void realServer()
    {
        const QString server = qEnvironmentVariable("KY_TEST_SERVER");
        if (server.isEmpty())
            QSKIP("KY_TEST_SERVER is not set; run scripts/test-server.sh");
        Ui ui({360, 720});
#if KY_BRAND_KROTRI
        QVERIFY(ui.click(QStringLiteral("useSelfHosted")));
#endif
        QVERIFY(ui.click(QStringLiteral("server")));
        ui.type(server);
        QVERIFY(ui.click(QStringLiteral("continue")));
        QVERIFY(ui.click(QStringLiteral("username")));
        ui.type(QStringLiteral("carol"));
        QVERIFY(ui.click(QStringLiteral("password")));
        ui.type(QStringLiteral("wrong"));
        QVERIFY(ui.click(QStringLiteral("signIn")));
        QTRY_VERIFY_WITH_TIMEOUT(ui.find(QStringLiteral("signInError")), 20000);
        Ui::settle(); // the wrong password is selected, to be typed over
        ui.type(qEnvironmentVariable("KY_TEST_PASSWORD"));
        QVERIFY(ui.click(QStringLiteral("signIn")));
        QTRY_VERIFY_WITH_TIMEOUT(ui.find(QStringLiteral("newChat")), 20000);
        QTRY_VERIFY(ui.core.state().value(QStringLiteral("online")).toBool());
        if (const QString shots = qEnvironmentVariable("KY_TEST_SHOTS"); !shots.isEmpty())
            ui.window->grabWindow().save(shots + QStringLiteral("/chat-account-360x720.png"));
        QCOMPARE(ui.find(QStringLiteral("serverName"))->property("text").toString(), QString(server).remove(QStringLiteral("https://")));

        QVERIFY(ui.click(QStringLiteral("nav-settings")));
        QVERIFY(ui.click(QStringLiteral("setUp")));
        QVERIFY(ui.click(QStringLiteral("firstNo")));
        QTRY_VERIFY(ui.find(QStringLiteral("notFirst")));
        QVERIFY(ui.click(QStringLiteral("notFirstCheck")));
        QVERIFY(ui.click(QStringLiteral("setUp"))); // still not set up, and asked again
        QVERIFY(ui.click(QStringLiteral("firstYes")));
        QTRY_VERIFY_WITH_TIMEOUT(ui.find(QStringLiteral("recoveryKey")), 20000);
        // Leaving before the key is saved sets nothing up.
        QVERIFY(ui.click(QStringLiteral("nav-chats")) && ui.click(QStringLiteral("nav-settings")));
        QVERIFY(ui.wait(QStringLiteral("recoveryLeft")));
        QVERIFY(ui.shows(QStringLiteral("Encryption is not set up for this account yet.")));
        QVERIFY(ui.click(QStringLiteral("leftOk")));
        QVERIFY(ui.click(QStringLiteral("setUp")) && ui.click(QStringLiteral("firstYes")));
        QTRY_VERIFY_WITH_TIMEOUT(ui.find(QStringLiteral("recoveryKey")), 20000);
        QVERIFY(ui.find(QStringLiteral("recoveryKey"))->property("text").toString().size() > 20);
        QVERIFY(ui.click(QStringLiteral("recoverySaved")));
        QVERIFY(ui.shows(QStringLiteral("This device is verified.")));
        QVERIFY(ui.click(QStringLiteral("offerStart")));
        QVERIFY(ui.shows(QStringLiteral("Waiting for the other device…")));
        QCOMPARE(misfits(ui), QStringList());

        QVERIFY(ui.click(QStringLiteral("nav-chats")));
        QVERIFY(ui.click(QStringLiteral("newChat")));
        QVERIFY(ui.click(QStringLiteral("tabChannel")));
        QVERIFY(ui.click(QStringLiteral("channelName")));
        ui.type(QStringLiteral("notes"));
        QVERIFY(ui.click(QStringLiteral("createChannel")));
        QVERIFY(ui.click(QStringLiteral("composer")));
        ui.type(QStringLiteral("sent from the app"));
        QVERIFY(ui.click(QStringLiteral("send")));
        QVERIFY(ui.shows(QStringLiteral("sent from the app")));
        QTRY_COMPARE(ui.find(QStringLiteral("composer"))->property("text").toString(), QString());

        QVERIFY(ui.click(QStringLiteral("back")));
        QVERIFY(ui.click(QStringLiteral("nav-settings")));
        QVERIFY(ui.shows(server));
        QVERIFY(ui.click(QStringLiteral("signOut")));
        QVERIFY(ui.click(QStringLiteral("confirmSignOut")));
        QTRY_VERIFY_WITH_TIMEOUT(ui.find(QStringLiteral("tryDemo")), 20000);
        QVERIFY(!ui.core.state().value(QStringLiteral("signed_in")).toBool());
    }

    void accountsShareNothing()
    {
        Ui ui;
        const QString word = QStringLiteral("zebra");
        const auto enter = [&ui] { return ui.click(QStringLiteral("tryDemo")) && ui.click(QStringLiteral("room-general")); };
        QVERIFY(enter());
        QVERIFY(ui.click(QStringLiteral("composer")));
        ui.type(word + QStringLiteral(" sent"));
        ui.key(Qt::Key_Return);
        QTRY_COMPARE(ui.find(QStringLiteral("composer"))->property("text").toString(), QString());
        QVERIFY(ui.click(QStringLiteral("composer")));
        ui.type(word + QStringLiteral(" draft"));
        QVERIFY(ui.click(QStringLiteral("nav-search")));
        ui.type(word);
        const QQuickItem* hits = ui.wait(QStringLiteral("hits"));
        QTRY_COMPARE(hits->property("count").toInt(), 1);
        ui.key(Qt::Key_N, Qt::ControlModifier);
        QVERIFY(ui.click(QStringLiteral("tabChannel")));
        QVERIFY(ui.click(QStringLiteral("channelName")));
        ui.type(word + QStringLiteral(" channel"));
        QMetaObject::invokeMethod(ui.window, "say", Q_ARG(QVariant, word + QStringLiteral(" failed")));
        ui.core.copy(word + QStringLiteral(" copied"));
        QVERIFY(holding(ui, word).size() > 5);

        // Leave while searches are under way: no answer may come once the account is gone.
        QJSValue late = ui.engine.newArray();
        ui.engine.globalObject().setProperty(QStringLiteral("late"), late);
        ui.engine.globalObject().setProperty(QStringLiteral("core"), ui.engine.newQObject(&ui.core));
        QJSEngine::setObjectOwnership(&ui.core, QJSEngine::CppOwnership);
        const QJSValue done = ui.engine.evaluate(QStringLiteral("(function() { if (!core.state.signed_in) late.push(1) })"));
        QJSValue query = ui.engine.newObject();
        query.setProperty(QStringLiteral("query"), word);
        for (int i = 0; i < 300; ++i)
            ui.core.call(QStringLiteral("search"), query, done);
        ui.core.call(QStringLiteral("signOut"));
        QTRY_VERIFY(!ui.core.state().value(QStringLiteral("signed_in")).toBool());
        Ui::settle(300);
        QCOMPARE(late.property(QStringLiteral("length")).toInt(), 0);
        QCOMPARE(holding(ui, word), QStringList());
        QCOMPARE(QGuiApplication::clipboard()->text(), QString());

        QVERIFY(enter());
        QVERIFY(ui.shows(QStringLiteral("The release checklist is green")));
        QCOMPARE(ui.find(QStringLiteral("composer"))->property("text").toString(), QString());
        QVERIFY(ui.click(QStringLiteral("nav-search")));
        QCOMPARE(ui.find(QStringLiteral("query"))->property("text").toString(), QString());
        QCOMPARE(holding(ui, word), QStringList());
        ui.type(word);
        QVERIFY(ui.shows(QStringLiteral("No matching messages.")));
    }

    // Each secret, and each way its place in the window ends.
    void secretsEndWithTheirPlace_data()
    {
        QTest::addColumn<QString>("step");
        QTest::addColumn<QString>("field"); // "" for a secret that is shown, not typed
        QTest::addColumn<QString>("end");
        const auto add = [](const char* step, const char* field, std::initializer_list<const char*> ends) {
            for (const char* end : ends)
                QTest::addRow("%s: %s", step, end) << QString::fromLatin1(step) << QString::fromLatin1(field) << QString::fromLatin1(end);
        };
        add("key", "typedKey", {"cancelCrypto", "keyVerify", "nav-chats", "hide"});
        add("join", "joinText", {"cancelCrypto", "joinGo", "nav-chats", "hide"});
        add("offer", "", {"cancelCrypto", "nav-chats", "hide"});
        add("saved", "", {"recoverySaved", "nav-chats", "hide"});
        add("password", "password", {"changeServer", "signIn"});
        add("code", "code", {"backToPassword", "verifyCode"});
        add("pair", "pairing", {"backToServer", "pairGo"});
    }
    void secretsEndWithTheirPlace()
    {
        QFETCH(QString, step);
        QFETCH(QString, field);
        QFETCH(QString, end);
        const QString word = QStringLiteral("zebra");
        Ui ui({360, 720});
        QObject* page = nullptr;
        const char* mode = "step";
        const bool signedIn = step == QLatin1String("key") || step == QLatin1String("join") || step == QLatin1String("offer") || step == QLatin1String("saved");
        if (signedIn) {
            mode = "mode";
            QVERIFY(ui.click(QStringLiteral("tryDemo")) && ui.click(QStringLiteral("nav-settings")));
            page = ui.wait(QStringLiteral("encryption"));
            QVERIFY(page);
            if (step == QLatin1String("offer"))
                page->setProperty("offer", QVariantMap{{QStringLiteral("text"), word}});
            if (step == QLatin1String("saved"))
                page->setProperty("recoveryKey", word);
        } else {
            page = ui.wait(QStringLiteral("signInPage"));
            // Nothing listens there, so signing in fails without leaving this machine.
            QVERIFY(page && page->setProperty("server", QVariantMap{{QStringLiteral("server"), QStringLiteral("https://localhost:1")}}));
        }
        page->setProperty(mode, step);
        if (step == QLatin1String("password")) {
            QVERIFY(ui.click(QStringLiteral("username")));
            ui.type(QStringLiteral("someone"));
        }
        if (!field.isEmpty()) {
            QVERIFY(ui.click(field));
            ui.type(word);
        }
        QVERIFY(!holding(ui, word).isEmpty());
        QCOMPARE(misfits(ui), QStringList());

        if (end == QLatin1String("hide")) {
            ui.window->hide();
            Ui::settle();
            ui.window->show();
            ui.window->requestActivate();
        } else {
            QVERIFY(ui.click(end));
        }
        QTRY_VERIFY(!page->property("busy").toBool());
        Ui::settle();
        QCOMPARE(holding(ui, word), QStringList());
        QCOMPARE(misfits(ui), QStringList());
        if (step == QLatin1String("saved") && end != QLatin1String("recoverySaved")) {
            QVERIFY(ui.click(QStringLiteral("nav-settings")));
            QVERIFY(ui.wait(QStringLiteral("recoveryLeft"))); // the user is told what happened
            QCOMPARE(misfits(ui), QStringList());
        }
        if (end == QLatin1String("recoverySaved")) { // the demo refuses, like a server that is away
            QVERIFY(ui.wait(QStringLiteral("cryptoError")));
            QVERIFY(ui.click(QStringLiteral("publishAgain")));
            QVERIFY(ui.wait(QStringLiteral("publishAgain")));
            QVERIFY(ui.click(QStringLiteral("cancelCrypto")));
            QCOMPARE(page->property("mode").toString(), QString());
        }
        if (!field.isEmpty()) { // and undo does not bring it back
            page->setProperty(mode, step);
            if (signedIn)
                QVERIFY(ui.click(QStringLiteral("nav-settings")));
            page->setProperty(mode, step);
            QVERIFY(ui.click(field));
            ui.key(Qt::Key_Z, Qt::ControlModifier);
            QCOMPARE(holding(ui, word), QStringList());
        }
    }

    void copiedSecretsLeaveTheClipboard()
    {
        Ui ui;
        QVERIFY(ui.click(QStringLiteral("tryDemo")) && ui.click(QStringLiteral("nav-settings")));
        QObject* page = ui.wait(QStringLiteral("encryption"));
        QVERIFY(page);
        const QString key = QStringLiteral("zebra key");
        QClipboard* clipboard = QGuiApplication::clipboard();
        QVERIFY(ui.core.secretLifetime >= std::chrono::minutes(1)); // time enough to paste it
        ui.core.secretLifetime = std::chrono::milliseconds(700);
        const auto copy = [&] {
            page->setProperty("recoveryKey", key);
            page->setProperty("mode", QStringLiteral("saved"));
            return ui.click(QStringLiteral("copyRecoveryKey")) && clipboard->text() == key;
        };
        QVERIFY(copy());
        QCOMPARE(clipboard->mimeData()->data(QStringLiteral("x-kde-passwordManagerHint")), QByteArray("secret"));
        QTRY_COMPARE(clipboard->text(), QString());
        // What was copied since stays, from this app or another.
        QVERIFY(copy());
        clipboard->setText(QStringLiteral("other"));
        Ui::settle(900);
        QCOMPARE(clipboard->text(), QStringLiteral("other"));
        QVERIFY(copy());
        ui.core.copy(QStringLiteral("a message"));
        Ui::settle(900);
        QCOMPARE(clipboard->text(), QStringLiteral("a message"));
    }

    void leavingTheDemo()
    {
        Ui ui;
        QVERIFY(ui.click(QStringLiteral("tryDemo")));
        QVERIFY(ui.wait(QStringLiteral("room-general")));
        QVERIFY(ui.click(QStringLiteral("nav-settings")));
        QVERIFY(ui.click(QStringLiteral("signOut")));
        QVERIFY(ui.wait(QStringLiteral("tryDemo")));
        QCOMPARE(ui.core.unread(), 0);
        QVERIFY(!QFile::exists(ui.dir.filePath(QStringLiteral("data")))); // nothing was written
    }
};

QTEST_MAIN(UiTest)
#include "UiTest.moc"
