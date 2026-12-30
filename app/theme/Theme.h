#pragma once

#include "theme/AppTheme.h"

#include <QColor>
#include <QObject>
#include <QQmlEngine>
#include <QSettings>
#include <QVariantList>

// The suite theme (AppTheme, from ky-ui) as live colours and sizes for QML. Follows the
// desktop's colour scheme and font size.
class Theme : public QObject
{
    Q_OBJECT
    QML_ELEMENT
    QML_SINGLETON
    // The choice: a pair of AppTheme::pairs(), and "system", "light" or "dark".
    Q_PROPERTY(QString pairId READ pairId NOTIFY changed)
    Q_PROPERTY(QString mode READ mode NOTIFY changed)
    // For the picker: {id, name, light, dark}, each half {bg, panel, inkStrong, accent, line}.
    Q_PROPERTY(QVariantList pairs READ pairs CONSTANT)
    Q_PROPERTY(bool dark MEMBER m_dark NOTIFY changed)
    Q_PROPERTY(QColor bg MEMBER m_bg NOTIFY changed)
    Q_PROPERTY(QColor panel MEMBER m_panel NOTIFY changed)
    Q_PROPERTY(QColor panelHover MEMBER m_panelHover NOTIFY changed)
    Q_PROPERTY(QColor ink MEMBER m_ink NOTIFY changed)
    Q_PROPERTY(QColor muted MEMBER m_muted NOTIFY changed) // ky-ui --ink-muted
    Q_PROPERTY(QColor inkStrong MEMBER m_inkStrong NOTIFY changed)
    Q_PROPERTY(QColor accent MEMBER m_accent NOTIFY changed)
    Q_PROPERTY(QColor accentSoft MEMBER m_accentSoft NOTIFY changed)
    Q_PROPERTY(QColor onAccent MEMBER m_onAccent NOTIFY changed)
    Q_PROPERTY(QColor line MEMBER m_line NOTIFY changed)
    Q_PROPERTY(QColor fieldLine MEMBER m_fieldLine NOTIFY changed)
    Q_PROPERTY(QColor danger MEMBER m_danger NOTIFY changed)
    Q_PROPERTY(QColor dangerSoft MEMBER m_dangerSoft NOTIFY changed)
    Q_PROPERTY(QColor warning MEMBER m_warning NOTIFY changed)
    Q_PROPERTY(QColor warningSoft MEMBER m_warningSoft NOTIFY changed)
    Q_PROPERTY(QColor success MEMBER m_success NOTIFY changed)
    Q_PROPERTY(QColor successSoft MEMBER m_successSoft NOTIFY changed)
    // The system font size over 10 pt: multiply every text size by it.
    Q_PROPERTY(double scale MEMBER m_scale NOTIFY changed)
    Q_PROPERTY(QString font MEMBER m_font CONSTANT)
    Q_PROPERTY(QString mono MEMBER m_mono CONSTANT)
    // Keep running after the window closes, to go on notifying.
    Q_PROPERTY(bool background READ background WRITE setBackground NOTIFY backgroundChanged)

public:
    explicit Theme(const QString& settingsFile, QObject* parent = nullptr);
    static Theme* create(QQmlEngine*, QJSEngine*);

    QString pairId() const { return m_selection.pairId; }
    QString mode() const;
    static QVariantList pairs();
    Q_INVOKABLE void setPair(const QString& pairId);
    Q_INVOKABLE void setMode(const QString& mode);
    bool background() const { return m_settings.value(QStringLiteral("background"), false).toBool(); }
    void setBackground(bool on);

signals:
    void changed();
    void backgroundChanged();

protected:
    bool eventFilter(QObject* watched, QEvent* event) override;

private:
    void select(const AppTheme::Selection& selection);
    void refresh();

    static Theme* s_instance;
    QSettings m_settings;
    AppTheme::Selection m_selection;
    bool m_dark = false;
    QColor m_bg, m_panel, m_panelHover, m_ink, m_muted, m_inkStrong, m_accent, m_accentSoft, m_onAccent, m_line, m_fieldLine;
    QColor m_danger, m_dangerSoft, m_warning, m_warningSoft, m_success, m_successSoft;
    double m_scale = 1;
    QString m_font = QStringLiteral("Space Grotesk");
    QString m_mono = QStringLiteral("IBM Plex Mono");
};
