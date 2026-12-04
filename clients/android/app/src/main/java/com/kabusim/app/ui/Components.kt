package com.kabusim.app.ui

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.filled.Check
import androidx.compose.material3.ButtonGroupDefaults
import androidx.compose.material3.FilledTonalIconButton
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.LoadingIndicator
import androidx.compose.material3.SegmentedListItem
import androidx.compose.material3.ToggleButton
import androidx.compose.material3.ToggleButtonDefaults
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.FilterChip
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import java.math.BigDecimal

/** Shared spacing roles: 4 / 8 / 12 / 16 / 24 dp. */
object Spacing {
    val xs = 4.dp
    val sm = 8.dp
    val md = 12.dp
    val lg = 16.dp
    val xl = 24.dp
}

@Composable
fun gainColor(): Color = if (isSystemInDarkTheme()) Color(0xFFFFB4AB) else Color(0xFFB3261E)

@Composable
fun lossColor(): Color = if (isSystemInDarkTheme()) Color(0xFFAAC7FF) else Color(0xFF0B57D0)

@Composable
fun AppCard(
    modifier: Modifier = Modifier,
    padding: Dp = 16.dp,
    spacing: Dp = 8.dp,
    content: @Composable ColumnScope.() -> Unit,
) {
    Card(
        modifier = modifier.fillMaxWidth(),
        shape = MaterialTheme.shapes.large,
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainer),
        elevation = CardDefaults.cardElevation(defaultElevation = 0.dp),
    ) {
        Column(Modifier.padding(padding), verticalArrangement = Arrangement.spacedBy(spacing), content = content)
    }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun SectionHead(title: String, trailing: String? = null) {
    Row(
        Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(Spacing.sm),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(title, Modifier.weight(1f), style = MaterialTheme.typography.titleMediumEmphasized, maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (trailing != null) {
            Text(
                trailing,
                Modifier.widthIn(max = 160.dp),
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                textAlign = TextAlign.End,
            )
        }
    }
}

@Composable
fun InfoRow(label: String, value: String, labelWeight: Float = 1f, valueWeight: Float = 1.6f) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.Top) {
        Text(label, Modifier.weight(labelWeight), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(value, Modifier.weight(valueWeight), style = MaterialTheme.typography.bodySmall, textAlign = TextAlign.End)
    }
}

@Composable
fun Pill(text: String, color: Color = MaterialTheme.colorScheme.secondaryContainer, contentColor: Color = MaterialTheme.colorScheme.onSecondaryContainer) {
    Surface(color = color, contentColor = contentColor, shape = CircleShape) {
        Text(text, Modifier.padding(horizontal = 10.dp, vertical = 3.dp), style = MaterialTheme.typography.labelMedium)
    }
}

@Composable
fun GainText(value: String?, modifier: Modifier = Modifier, text: String = signedMoney(value), style: androidx.compose.ui.text.TextStyle = MaterialTheme.typography.bodyMedium) {
    val tone = when {
        numeric(value) > BigDecimal.ZERO -> gainColor()
        numeric(value) < BigDecimal.ZERO -> lossColor()
        else -> MaterialTheme.colorScheme.onSurfaceVariant
    }
    Text(text, modifier = modifier, color = tone, style = style, fontWeight = FontWeight.Medium)
}

@Composable
fun ErrorBox(message: String) {
    Surface(color = MaterialTheme.colorScheme.errorContainer, shape = MaterialTheme.shapes.medium) {
        Text(message, Modifier.padding(Spacing.md), color = MaterialTheme.colorScheme.onErrorContainer, style = MaterialTheme.typography.bodyMedium)
    }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun Loading(text: String = "読み込み中") {
    Column(Modifier.fillMaxWidth().padding(Spacing.xl), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
        LoadingIndicator()
        Text(text, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodyMedium)
    }
}

@Composable
fun EmptyText(text: String) {
    Text(text, Modifier.fillMaxWidth().padding(vertical = Spacing.lg), color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodyMedium)
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun AppButton(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true, danger: Boolean = false) {
    Button(
        onClick = onClick,
        modifier = modifier.heightIn(min = 48.dp),
        enabled = enabled,
        shapes = ButtonDefaults.shapes(),
        colors = if (danger) ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error, contentColor = MaterialTheme.colorScheme.onError)
        else ButtonDefaults.buttonColors(),
    ) { Text(text, style = MaterialTheme.typography.labelLarge) }
}

@Composable
fun QuietButton(text: String, enabled: Boolean = true, onClick: () -> Unit) {
    TextButton(onClick = onClick, enabled = enabled) { Text(text, style = MaterialTheme.typography.labelLarge) }
}

@Composable
fun FieldLabel(text: String) {
    Text(text, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
}


/** Expressive connected button group for one-of-N choices. */
@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun <T> SingleChoiceSegments(
    value: T,
    options: List<Pair<T, String>>,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    onChange: (T) -> Unit,
) {
    Row(
        modifier.fillMaxWidth().selectableGroup(),
        horizontalArrangement = Arrangement.spacedBy(ButtonGroupDefaults.ConnectedSpaceBetween),
    ) {
        options.forEachIndexed { index, (option, label) ->
            val checked = value == option
            ToggleButton(
                checked = checked,
                onCheckedChange = { if (!checked) onChange(option) },
                enabled = enabled,
                modifier = Modifier.weight(1f).heightIn(min = 48.dp).semantics { role = Role.RadioButton; selected = checked },
                shapes = when (index) {
                    0 -> ButtonGroupDefaults.connectedLeadingButtonShapes()
                    options.lastIndex -> ButtonGroupDefaults.connectedTrailingButtonShapes()
                    else -> ButtonGroupDefaults.connectedMiddleButtonShapes()
                },
            ) {
                // Selection reads from the filled, morphed shape; no check
                // glyph so short Japanese labels never truncate.
                Text(label, maxLines = 1, softWrap = false)
            }
        }
    }
}

/** Grouped (segmented) list of rows: the expressive list container. */
@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun <T> GroupedList(
    items: List<T>,
    modifier: Modifier = Modifier,
    onClick: ((T) -> Unit)? = null,
    clickable: (T) -> Boolean = { true },
    leading: (@Composable (T) -> Unit)? = null,
    trailing: (@Composable (T) -> Unit)? = null,
    supporting: (@Composable (T) -> Unit)? = null,
    headline: @Composable (T) -> Unit,
) {
    Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(ListItemDefaults.SegmentedGap)) {
        items.forEachIndexed { index, item ->
            val shapes = ListItemDefaults.segmentedShapes(index = index, count = items.size)
            val colors = ListItemDefaults.segmentedColors(containerColor = MaterialTheme.colorScheme.surfaceContainer)
            if (onClick != null && clickable(item)) {
                SegmentedListItem(
                    onClick = { onClick(item) },
                    shapes = shapes,
                    colors = colors,
                    leadingContent = leading?.let { { it(item) } },
                    trailingContent = trailing?.let { { it(item) } },
                    supportingContent = supporting?.let { { it(item) } },
                ) { headline(item) }
            } else {
                SegmentedListItem(
                    shapes = shapes,
                    colors = colors,
                    leadingContent = leading?.let { { it(item) } },
                    trailingContent = trailing?.let { { it(item) } },
                    supportingContent = supporting?.let { { it(item) } },
                ) { headline(item) }
            }
        }
    }
}

/** Large emphasized figure with a label above (hero numbers). */
@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun HeroFigure(label: String, value: String, modifier: Modifier = Modifier, sub: (@Composable () -> Unit)? = null) {
    Column(modifier, verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Text(label, style = MaterialTheme.typography.labelLarge, color = mutedContent())
        Text(value, style = MaterialTheme.typography.displaySmallEmphasized, maxLines = 1)
        sub?.invoke()
    }
}

/** Secondary text that stays readable on whatever container it sits on (e.g. the primaryContainer hero card). */
@Composable
private fun mutedContent(): Color = LocalContentColor.current.copy(alpha = 0.74f)

/** Small labelled figure for KPI rows. */
@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun Figure(label: String, value: String, modifier: Modifier = Modifier, valueColor: Color = Color.Unspecified, sub: String? = null) {
    Column(modifier, verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Text(label, style = MaterialTheme.typography.labelMedium, color = mutedContent(), maxLines = 1)
        Text(value, style = MaterialTheme.typography.titleMediumEmphasized, color = valueColor, maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (sub != null) Text(sub, style = MaterialTheme.typography.bodySmall, color = mutedContent(), maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
fun SelectChip(
    label: String,
    selected: Boolean,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
) {
    FilterChip(
        selected = selected,
        onClick = onClick,
        label = { Text(label, maxLines = 1) },
        modifier = modifier.heightIn(min = 48.dp),
    )
}


@OptIn(ExperimentalMaterial3Api::class, ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun PageTopBar(
    title: String,
    subtitle: String? = null,
    onBack: () -> Unit,
    actions: @Composable RowScope.() -> Unit = {},
) {
    TopAppBar(
        title = {
            Column(Modifier.fillMaxWidth()) {
                Text(title, style = MaterialTheme.typography.titleLargeEmphasized, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (subtitle != null) Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        },
        navigationIcon = { FilledTonalIconButton(onClick = onBack, shapes = IconButtonDefaults.shapes()) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "戻る") } },
        actions = actions,
        colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
        windowInsets = WindowInsets(0, 0, 0, 0),
    )
}

/** Day change as a tonal pill: red container for a rise, blue for a fall. */
/** Buy/sell intent tag: red for buy, blue for sell (Japanese market convention), in both themes. */
@Composable
fun SidePill(text: String, buy: Boolean) {
    val dark = isSystemInDarkTheme()
    val bg = if (buy) (if (dark) Color(0xFF5C1A1B) else Color(0xFFFFDAD6)) else (if (dark) Color(0xFF173A66) else Color(0xFFD6E3FF))
    val fg = if (buy) (if (dark) Color(0xFFFFB4AB) else Color(0xFF93000A)) else (if (dark) Color(0xFFAAC7FF) else Color(0xFF0B3D91))
    Pill(text, bg, fg)
}

@Composable
fun ChangePill(change: String?) {
    val n = numeric(change)
    val dark = isSystemInDarkTheme()
    val (bg, fg) = when {
        n > BigDecimal.ZERO -> (if (dark) Color(0xFF5C1A1B) else Color(0xFFFFDAD6)) to (if (dark) Color(0xFFFFB4AB) else Color(0xFF93000A))
        n < BigDecimal.ZERO -> (if (dark) Color(0xFF173A66) else Color(0xFFD6E3FF)) to (if (dark) Color(0xFFAAC7FF) else Color(0xFF0B3D91))
        else -> MaterialTheme.colorScheme.surfaceContainerHighest to MaterialTheme.colorScheme.onSurfaceVariant
    }
    Surface(color = bg, contentColor = fg, shape = CircleShape) {
        Text(percent(change), Modifier.padding(horizontal = 8.dp, vertical = 2.dp), style = MaterialTheme.typography.labelMedium, fontWeight = FontWeight.SemiBold)
    }
}
