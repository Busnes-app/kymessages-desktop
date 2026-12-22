#pragma once

#include <QAbstractListModel>
#include <QJSValue>
#include <QQmlEngine>
#include <QVariantMap>

// A list of JavaScript objects, each with an `id`, as the role `row`. load() replaces the list
// by moving, adding and updating rows, so a view keeps its place and its focus.
class RowModel : public QAbstractListModel
{
    Q_OBJECT
    QML_ELEMENT
    Q_PROPERTY(int count READ rowCount NOTIFY countChanged)

public:
    using QAbstractListModel::QAbstractListModel;

    int rowCount(const QModelIndex& parent = {}) const override { return parent.isValid() ? 0 : static_cast<int>(m_rows.size()); }
    QVariant data(const QModelIndex& index, int role) const override;
    QHash<int, QByteArray> roleNames() const override { return {{Qt::UserRole, "row"}}; }

    Q_INVOKABLE void load(const QJSValue& rows) { setRows(rows.toVariant().toList()); }
    void setRows(const QVariantList& rows);
    Q_INVOKABLE int find(const QString& id) const { return find(id, 0); }

signals:
    void countChanged();

private:
    int find(const QString& id, int from) const;
    QList<QVariantMap> m_rows;
};
