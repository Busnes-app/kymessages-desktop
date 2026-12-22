#include "RowModel.h"

#include <QSet>

namespace {
QString idOf(const QVariantMap& row)
{
    return row.value(QStringLiteral("id")).toString();
}
}

QVariant RowModel::data(const QModelIndex& index, int role) const
{
    if (!checkIndex(index, CheckIndexOption::IndexIsValid) || role != Qt::UserRole)
        return {};
    return m_rows.at(index.row());
}

int RowModel::find(const QString& id, int from) const
{
    for (int i = from; i < m_rows.size(); ++i) {
        if (idOf(m_rows.at(i)) == id)
            return i;
    }
    return -1;
}

void RowModel::setRows(const QVariantList& rows)
{
    const qsizetype before = m_rows.size();
    QSet<QString> keep;
    for (const QVariant& row : rows)
        keep.insert(idOf(row.toMap()));
    for (int i = static_cast<int>(m_rows.size()) - 1; i >= 0; --i) {
        if (!keep.contains(idOf(m_rows.at(i)))) {
            beginRemoveRows({}, i, i);
            m_rows.removeAt(i);
            endRemoveRows();
        }
    }
    for (int i = 0; i < rows.size(); ++i) {
        const QVariantMap row = rows.at(i).toMap();
        const int at = find(idOf(row), i);
        if (at < 0) {
            beginInsertRows({}, i, i);
            m_rows.insert(i, row);
            endInsertRows();
            continue;
        }
        if (at != i) {
            beginMoveRows({}, at, at, {}, i);
            m_rows.move(at, i);
            endMoveRows();
        }
        if (m_rows.at(i) != row) {
            m_rows[i] = row;
            emit dataChanged(index(i), index(i));
        }
    }
    if (m_rows.size() != before)
        emit countChanged();
}
