#pragma once

#include "App.h"
#include "Core.h"
#include "theme/Theme.h"

#include <QCoreApplication>
#include <QImage>
#include <QQmlApplicationEngine>
#include <QQuickItem>
#include <QQuickWindow>
#include <QTemporaryDir>
#include <QTest>

// The whole app over its real core, in a throwaway folder, driven as a user would.
class Ui
{
public:
    QTemporaryDir dir;
    Core core{dir.path() + QStringLiteral("/data")};
    Theme theme{dir.path() + QStringLiteral("/settings.ini")};
    QQmlApplicationEngine engine;
    QQuickWindow* window = nullptr;

    explicit Ui(QSize size = {1280, 800})
    {
        prepareEngine(engine);
        engine.loadFromModule("com.kysecurity.chat", "Main");
        if (engine.rootObjects().isEmpty())
            qFatal("Main.qml did not load");
        window = qobject_cast<QQuickWindow*>(engine.rootObjects().constFirst());
        window->resize(size);
        window->requestActivate();
        settle();
    }

    static void settle(int ms = 60) { QTest::qWait(ms); }

    // Every item that can be seen, from the back to the front.
    QList<QQuickItem*> items() const
    {
        QList<QQuickItem*> all;
        collect(window->contentItem(), all);
        return all;
    }
    // The front visible item with a name; one that is scrolled away only when no other is there.
    QQuickItem* find(const QString& name) const
    {
        const QList<QQuickItem*> all = items();
        QQuickItem* away = nullptr;
        for (auto it = all.crbegin(); it != all.crend(); ++it) {
            if ((*it)->objectName() != name)
                continue;
            if (inSight(*it))
                return *it;
            if (!away)
                away = *it;
        }
        return away;
    }
    QQuickItem* wait(const QString& name) const
    {
        QQuickItem* item = nullptr;
        (void)QTest::qWaitFor([&] { return (item = find(name)) != nullptr; }, 5000);
        if (!item)
            qWarning("nothing named %s", qPrintable(name));
        settle(); // popups open with a transition
        return find(name);
    }
    bool click(const QString& name) const
    {
        const QQuickItem* item = wait(name);
        if (!item)
            return false;
        // Scroll to it, as a user would.
        for (QQuickItem* up = item->parentItem(); up && !inSight(item); up = up->parentItem()) {
            if (!up->inherits("QQuickFlickable"))
                continue;
            const qreal y = up->property("contentItem").value<QQuickItem*>()->mapFromItem(item, {0, item->height() / 2}).y();
            up->setProperty("contentY", qBound(0.0, y - up->height() / 2, qMax(0.0, up->property("contentHeight").toReal() - up->height())));
            settle();
        }
        QTest::mouseClick(window, Qt::LeftButton, {}, item->mapToScene({item->width() / 2, item->height() / 2}).toPoint());
        settle(120);
        return true;
    }
    // Whether some visible text contains words.
    bool shows(const QString& words) const
    {
        return QTest::qWaitFor([&] {
            for (const QQuickItem* item : items()) {
                if (item->property("text").toString().contains(words))
                    return true;
            }
            return false;
        }, 5000);
    }
    void type(const QString& text) const
    {
        for (const QChar c : text)
            QTest::keyClick(window, c.toLatin1());
        settle();
    }
    void key(Qt::Key key, Qt::KeyboardModifiers modifiers = {}) const
    {
        QTest::keyClick(window, key, modifiers);
        settle(120);
    }

private:
    static bool inSight(const QQuickItem* item)
    {
        const QPointF centre = item->mapToScene({item->width() / 2, item->height() / 2});
        for (const QQuickItem* up = item->parentItem(); up; up = up->parentItem()) {
            if ((up->clip() || !up->parentItem()) && !up->contains(up->mapFromScene(centre)))
                return false;
        }
        return true;
    }
    static void collect(QQuickItem* item, QList<QQuickItem*>& all)
    {
        if (!item->isVisible() || item->opacity() == 0)
            return;
        all.append(item);
        QList<QQuickItem*> children = item->childItems();
        std::stable_sort(children.begin(), children.end(), [](const QQuickItem* a, const QQuickItem* b) { return a->z() < b->z(); });
        for (QQuickItem* child : std::as_const(children))
            collect(child, all);
    }
};

// Finds what does not fit or is too small for a finger, among what can be seen.
inline QStringList misfits(const Ui& ui)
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

// The windows that a page has to fit.
inline void sizes()
{
    QTest::addColumn<QSize>("size");
    QTest::newRow("phone") << QSize(360, 720);
    QTest::newRow("landscape") << QSize(720, 360);
    QTest::newRow("tablet") << QSize(700, 900);
    QTest::newRow("desktop") << QSize(1280, 800);
}
