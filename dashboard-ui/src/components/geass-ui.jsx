import { Link } from "@tanstack/react-router";
import { useSettingsRail } from "@/layout/SettingsShell";
import { RailInput, RailSelect, RailTextarea } from "@/components/rail-controls";
import { GeassLogo } from "@/components/GeassLogo";
import {
  Alert,
  Badge as MantineBadge,
  Button as MantineButton,
  Center,
  Checkbox as MantineCheckbox,
  Group,
  NativeSelect,
  Paper,
  Progress,
  Stack,
  Switch as MantineSwitch,
  Table as MantineTable,
  Text,
  Textarea as MantineTextarea,
  TextInput,
  Title,
} from "@mantine/core";
import { Box as BoxIcon } from "lucide-react";

export const Checkbox = MantineCheckbox;
export const Switch = MantineSwitch;

const buttonVariant = { default: "filled", outline: "default", ghost: "subtle", danger: "filled", signal: "filled" };
const buttonColor = { default: "signal", outline: "gray", ghost: "gray", danger: "red", signal: "signal" };

export function Button({ variant = "default", size, leftSection, fullWidth, style, children, ...props }) {
  const mantineSize = size === "sm" ? "compact-sm" : size === "icon" ? "compact-sm" : "sm";
  const isDanger = variant === "danger";
  return (
    <MantineButton
      variant={buttonVariant[variant] || "filled"}
      color={isDanger ? "red" : buttonColor[variant] || "cf"}
      data-geass-variant={isDanger ? "danger" : undefined}
      size={mantineSize}
      leftSection={leftSection}
      fullWidth={fullWidth}
      style={{
        alignSelf: fullWidth ? undefined : "flex-start",
        ...style,
      }}
      {...props}
    >
      {children}
    </MantineButton>
  );
}

export function Muted({ children, size = "sm", ...props }) {
  return <Text size={size} c="dimmed" {...props}>{children}</Text>;
}

export function Badge({ children, tone = "neutral" }) {
  const color = tone === "success" ? "signal" : tone === "danger" ? "red" : tone === "warning" ? "yellow" : tone === "signal" ? "yellow" : "gray";
  // Mantine's own text color for these two is too light to read on a light background.
  const text = tone === "warning" ? "var(--geass-warning)" : tone === "danger" ? "var(--geass-critical-text)" : undefined;
  return <MantineBadge color={color} style={text ? { "--badge-color": text } : undefined} variant={tone === "neutral" ? "outline" : "light"} tt="none" fw={500} radius="sm">{children}</MantineBadge>;
}

const formInputClassNames = {
  root: "rw-form-control",
  label: "rw-form-label",
  description: "rw-form-hint",
  input: "rw-form-input",
  section: "rw-form-section",
  wrapper: "rw-form-input-wrap",
};

function mergeClassNames(base, extra) {
  if (!extra) return base;
  const merged = { ...base };
  Object.keys(extra).forEach((key) => {
    merged[key] = extra[key] ? `${base[key] || ""} ${extra[key]}`.trim() : base[key];
  });
  return merged;
}

export function Input({ classNames, className, ...props }) {
  const railway = useSettingsRail();
  if (railway) {
    return <RailInput className={className} {...props} />;
  }
  return <TextInput classNames={mergeClassNames(formInputClassNames, classNames)} className={className} {...props} />;
}

export function Textarea({ rows = 4, classNames, className, ...props }) {
  const railway = useSettingsRail();
  if (railway) {
    return <RailTextarea rows={rows} className={className} {...props} />;
  }
  return (
    <MantineTextarea
      autosize
      minRows={rows}
      classNames={mergeClassNames({ ...formInputClassNames, input: "rw-form-input rw-form-textarea" }, classNames)}
      className={className}
      {...props}
    />
  );
}

export function Select({ children, classNames, className, ...props }) {
  const railway = useSettingsRail();
  if (railway) {
    return <RailSelect className={className} {...props}>{children}</RailSelect>;
  }
  return (
    <NativeSelect classNames={mergeClassNames(formInputClassNames, classNames)} className={className} {...props}>
      {children}
    </NativeSelect>
  );
}

export function Field({ label, children, description, className }) {
  const railway = useSettingsRail();
  const rootClass = railway
    ? ["rw-rail-field", className].filter(Boolean).join(" ")
    : ["rw-form-field", className].filter(Boolean).join(" ");
  const labelClass = railway ? "rw-rail-label" : "rw-form-label";
  const hintClass = railway ? "rw-rail-hint" : "rw-form-hint";
  return (
    <div className={rootClass}>
      {label ? <span className={labelClass}>{label}</span> : null}
      {children}
      {description ? <span className={hintClass}>{description}</span> : null}
    </div>
  );
}

export function DataTable({ columns, rows, empty, getRowKey, onRowClick, rowClassName }) {
  if (!rows?.length) {
    if (empty == null) return null;
    return typeof empty === "string" ? <Text size="sm" c="dimmed">{empty}</Text> : empty;
  }
  return (
    <MantineTable.ScrollContainer minWidth={480}>
      <MantineTable highlightOnHover={Boolean(onRowClick)} withRowBorders verticalSpacing="sm" horizontalSpacing="md">
        <MantineTable.Thead>
          <MantineTable.Tr>
            {columns.map((col) => (
              <MantineTable.Th key={col.key || col.label} ta={col.align}>{col.label}</MantineTable.Th>
            ))}
          </MantineTable.Tr>
        </MantineTable.Thead>
        <MantineTable.Tbody>
          {rows.map((row, index) => {
            const mark = rowClassName ? rowClassName(row, index) : "";
            return (
            <MantineTable.Tr
              key={getRowKey ? getRowKey(row, index) : index}
              onClick={onRowClick ? () => onRowClick(row, index) : undefined}
              bg={String(mark).includes("selected") ? "color-mix(in srgb, var(--geass-signal) 8%, transparent)" : undefined}
              style={{ cursor: onRowClick ? "pointer" : undefined, opacity: String(mark).includes("disabled") ? 0.45 : 1 }}
            >
              {columns.map((col) => (
                <MantineTable.Td key={col.key || col.label} ta={col.align}>
                  {col.render ? col.render(row, index) : row[col.key]}
                </MantineTable.Td>
              ))}
            </MantineTable.Tr>
            );
          })}
        </MantineTable.Tbody>
      </MantineTable>
    </MantineTable.ScrollContainer>
  );
}

export function KeyValueTable({ items, empty }) {
  if (!items?.length) {
    if (empty == null) return null;
    return typeof empty === "string" ? <Text size="sm" c="dimmed">{empty}</Text> : empty;
  }
  return (
    <MantineTable withRowBorders verticalSpacing="xs">
      <MantineTable.Tbody>
        {items.map((entry) => (
          <MantineTable.Tr key={entry.label}>
            <MantineTable.Th w="34%">{entry.label}</MantineTable.Th>
            <MantineTable.Td>{entry.value ?? "—"}</MantineTable.Td>
          </MantineTable.Tr>
        ))}
      </MantineTable.Tbody>
    </MantineTable>
  );
}

export function PageHeader({ leading, title, description, actions }) {
  return (
    <Group justify="space-between" align="flex-end" wrap="wrap">
      <Group gap="sm" wrap="nowrap" align="center">
        {leading}
        <div>
          {title && (typeof title === "string" ? <Title order={1}>{title}</Title> : title)}
          {description && <Text size="sm" c="dimmed" className="rw-page-description">{description}</Text>}
        </div>
      </Group>
      {actions ? <Group gap="xs">{actions}</Group> : null}
    </Group>
  );
}

export function MetricPanel({ label, value, children }) {
  return (
    <Paper withBorder radius="md" p="md">
      {(label || value != null) && (
        <Group justify="space-between" mb={children ? "sm" : 0}>
          {label ? <Text size="sm">{label}</Text> : <span />}
          {value != null && value !== "" ? <Text fz={20} fw={600}>{value}</Text> : null}
        </Group>
      )}
      {children}
    </Paper>
  );
}

export function Empty({ icon: Icon = BoxIcon, title, description, action }) {
  return (
    <Center py={48}>
      <Stack align="center" gap="xs">
        <Icon size={28} />
        <Title order={3}>{title}</Title>
        {description ? <Text size="sm" c="dimmed" ta="center" maw={420}>{description}</Text> : null}
        {action}
      </Stack>
    </Center>
  );
}

export function DetailTabs({ value, tabs, hrefFor, labels = {} }) {
  const label = (tab) => labels[tab] || tab.charAt(0).toUpperCase() + tab.slice(1);
  return (
    <div className="rw-tabs">
      {tabs.map((tab) => (
        <Link key={tab} to={hrefFor(tab)} className={value === tab ? "rw-tab rw-tab-on" : "rw-tab"}>
          {label(tab)}
        </Link>
      ))}
    </div>
  );
}

/** Same look as DetailTabs, for panels that switch tabs without routing. */
export function DetailTabsButtons({ value, tabs, onChange, className }) {
  return (
    <div className={className ? `rw-tabs ${className}` : "rw-tabs"}>
      {tabs.map((tab) => {
        const id = tab.id ?? tab;
        const label = tab.label ?? (typeof tab === "string" ? tab.charAt(0).toUpperCase() + tab.slice(1) : id);
        return (
          <button
            key={id}
            type="button"
            className={value === id ? "rw-tab rw-tab-on rw-tab-btn" : "rw-tab rw-tab-btn"}
            onClick={() => onChange(id)}
          >
            {label}
          </button>
        );
      })}
    </div>
  );
}

export function PageSection({ title, description, actions, children, plain = false }) {
  const body = plain ? children : (
    <Paper withBorder radius={0} p="md" shadow="none" className="rw-settings-mantine-panel">{children}</Paper>
  );
  return (
    <Stack gap={6} className="rw-page-section">
      {(title || description || actions) && (
        <Group justify="space-between" align="flex-end" wrap="wrap">
          <Stack gap={2}>
            {title ? <Text fw={600} size="sm" className="rw-page-section-title">{title}</Text> : null}
            {description ? <Text size="sm" c="dimmed">{description}</Text> : null}
          </Stack>
          {actions}
        </Group>
      )}
      {body}
    </Stack>
  );
}

export function FormStack({ children, onSubmit, className, ...formProps }) {
  const content = <Stack gap="md" className={["rw-form-stack", className].filter(Boolean).join(" ")}>{children}</Stack>;
  if (onSubmit) return <form onSubmit={onSubmit} className="rw-form" {...formProps}>{content}</form>;
  return content;
}

export function DangerZone({ children }) {
  return <Stack gap="sm" mt="xl">{children}</Stack>;
}

export function PendingBanner({ message, action }) {
  return (
    <Alert color="yellow" variant="light">
      <Group justify="space-between" wrap="wrap">
        <Text size="sm">{message}</Text>
        {action}
      </Group>
    </Alert>
  );
}

export function CapacityBar({ value }) {
  const color = value >= 90 ? "red" : value >= 70 ? "yellow" : "signal";
  return <Progress value={value} color={color} size="sm" mt="sm" aria-label={`${value}% utilized`} />;
}

export function LoginPanel({ children }) {
  return (
    <div className="rw-login">
      <div className="rw-login-card">
        <GeassLogo className="rw-login-logo" height={30} width={113} />
        {children}
      </div>
    </div>
  );
}
