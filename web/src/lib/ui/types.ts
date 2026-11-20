// Shared prop types for lib/ui components.

export interface Column {
	label: string;
	numeric?: boolean;
	hideLabel?: boolean; // visually hide the header text (still read by screen readers)
}
