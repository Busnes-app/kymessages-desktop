#include "theme/Theme.h"

#include <QEvent>
#include <QFont>
#include <QGuiApplication>
#include <QPalette>
#include <QStyleHints>

namespace {

QColor colour(quint32 rgb)
{
    return QColor::fromRgb(rgb | 0xFF000000);
}

bool systemDark()
{
    auto hint = AppTheme::SystemScheme::Unknown;
    switch (QGuiApplication::styleHints()->colorScheme()) {
    case Qt::ColorScheme::Dark:
        hint = AppTheme::SystemScheme::Dark;
        break;
    case Qt::ColorScheme::Light:
        hint = AppTheme::SystemScheme::Light;
        break;
    case Qt::ColorScheme::Unknown:
        break;
    }
    return AppTheme::systemPrefersDark(hint, QGuiApplication::palette().color(QPalette::Window).rgb() & 0xFFFFFF);
}

double systemScale()
{
    const QFont font = QGuiApplication::font();
    const double scale = font.pointSizeF() > 0 ? font.pointSizeF() / 10 : font.pixelSize() / (10.0 * 96 / 72);
    return scale > 0 ? scale : 1;
}

} // namespace

Theme* Theme::s_instance = nullptr;

Theme::Theme(const QString& settingsFile, QObject* parent)
    : QObject(parent)
    , m_settings(settingsFile, QSettings::IniFormat)
    , m_selection(AppTheme::selectionFor(m_settings.value(QStringLiteral("theme")).toString()))
{
    s_instance = this;
    refresh();
    connect(QGuiApplication::styleHints(), &QStyleHints::colorSchemeChanged, this, &Theme::refresh);
    qApp->installEventFilter(this);
}

Theme* Theme::create(QQmlEngine*, QJSEngine*)
{
    Q_ASSERT(s_instance);
    QJSEngine::setObjectOwnership(s_instance, QJSEngine::CppOwnership);
    return s_instance;
}

bool Theme::eventFilter(QObject* watched, QEvent* event)
{
    if (watched == qApp && (event->type() == QEvent::ApplicationPaletteChange || event->type() == QEvent::ApplicationFontChange))
        refresh();
    return QObject::eventFilter(watched, event);
}

QString Theme::mode() const
{
    switch (m_selection.mode) {
    case AppTheme::Mode::Light:
        return QStringLiteral("light");
    case AppTheme::Mode::Dark:
        return QStringLiteral("dark");
    case AppTheme::Mode::System:
        break;
    }
    return QStringLiteral("system");
}

QVariantList Theme::pairs()
{
    const auto half = [](const QString& id) {
        const ThemePalette p = AppTheme::findHalf(id)->palette;
        return QVariantMap{{QStringLiteral("bg"), colour(p.bg)}, {QStringLiteral("panel"), colour(p.panel)},
                           {QStringLiteral("inkStrong"), colour(p.inkStrong)}, {QStringLiteral("accent"), colour(p.accent)},
                           {QStringLiteral("line"), colour(p.line)}};
    };
    QVariantList list;
    for (const AppTheme::Pair& p : AppTheme::pairs())
        list.append(QVariantMap{{QStringLiteral("id"), p.id}, {QStringLiteral("name"), p.name},
                                {QStringLiteral("light"), half(p.lightId)}, {QStringLiteral("dark"), half(p.darkId)}});
    return list;
}

void Theme::setPair(const QString& pairId)
{
    if (AppTheme::findPair(pairId))
        select({pairId, m_selection.mode});
}

void Theme::setMode(const QString& mode)
{
    select({m_selection.pairId, mode == QLatin1String("light") ? AppTheme::Mode::Light
                                : mode == QLatin1String("dark") ? AppTheme::Mode::Dark
                                                                : AppTheme::Mode::System});
}

void Theme::select(const AppTheme::Selection& selection)
{
    m_selection = selection;
    m_settings.setValue(QStringLiteral("theme"), AppTheme::savedId(selection));
    refresh();
}

void Theme::setBackground(bool on)
{
    if (on == background())
        return;
    m_settings.setValue(QStringLiteral("background"), on);
    emit backgroundChanged();
}

void Theme::refresh()
{
    const AppTheme::Half& half = AppTheme::resolve(m_selection, systemDark());
    const ThemePalette& p = half.palette;
    m_dark = half.dark;
    m_bg = colour(p.bg);
    m_panel = colour(p.panel);
    m_panelHover = colour(ThemePalette::mix(p.panel, 93, p.inkStrong));
    m_ink = colour(p.ink);
    m_muted = colour(ThemePalette::mix(p.ink, 90, p.panel));
    m_inkStrong = colour(p.inkStrong);
    m_accent = colour(p.accent);
    m_accentSoft = colour(p.accentSoft);
    m_onAccent = colour(p.onAccent);
    m_line = colour(p.line);
    m_fieldLine = colour(ThemePalette::mix(p.inkStrong, 60, p.bg)); // ky-ui --ky-field-border
    m_danger = colour(p.danger);
    m_dangerSoft = colour(p.statusSoft(p.danger));
    m_warning = colour(p.warning);
    m_warningSoft = colour(p.statusSoft(p.warning));
    m_success = colour(p.success);
    m_successSoft = colour(p.statusSoft(p.success));
    m_scale = systemScale();
    emit changed();
}
