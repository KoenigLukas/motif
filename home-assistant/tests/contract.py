"""Checks requests and answers against contracts/openapi/app-api.yaml.

The fake server of these tests is written by hand; this keeps it, and the
requests of the integration, from drifting away from the real App API.
"""

from pathlib import Path
import re
from typing import Any

from jsonschema import Draft202012Validator
from referencing import Registry, Resource
from referencing.exceptions import Unresolvable
from referencing.jsonschema import DRAFT202012
import yaml

_CONTRACTS = Path(__file__).parents[2] / "contracts" / "openapi"
_APP = "file:///app-api.yaml"


class Contract:
    """The App API document, by operation."""

    def __init__(self) -> None:
        """Read the document and the one it shares schemas with."""
        self._registry = Registry().with_resources(
            (
                f"file:///{name}",
                Resource.from_contents(
                    yaml.load(
                        (_CONTRACTS / name).read_text(encoding="utf-8"),
                        # Timestamps stay strings, as they are in JSON.
                        _JsonLoader,
                    ),
                    default_specification=DRAFT202012,
                ),
            )
            for name in ("app-api.yaml", "common.yaml")
        )
        document = self._registry.contents(_APP)
        self._operations = [
            (method.upper(), _path_pattern(path), path, operation["operationId"])
            for path, item in document["paths"].items()
            for method, operation in item.items()
            if method in ("get", "post", "put", "patch", "delete")
        ]

    def operation(self, method: str, path: str) -> tuple[str, str]:
        """Return the operationId and the template of a request's path."""
        for operation_method, pattern, template, operation_id in self._operations:
            if operation_method == method and pattern.fullmatch(path):
                return operation_id, template
        raise AssertionError(f"{method} {path} is not in the App API")

    def accepts_token(self, method: str, template: str) -> bool:
        """Tell whether an operation is open to a device token (ADR 0161)."""
        pointer = f"{_pointer(template)}/{method.lower()}/security"
        return any("deviceToken" in scheme for scheme in self._lookup(pointer) or [])

    def check_request(self, method: str, template: str, body: Any) -> None:
        """Check a request's JSON body."""
        pointer = f"{_pointer(template)}/{method.lower()}/requestBody"
        content = self._lookup(pointer)
        if body is None:
            assert not (content or {}).get("required"), f"{method} {template}: no body"
            return
        assert content, f"{method} {template} takes no body"
        self._validate(f"{pointer}/content/application~1json/schema", body)

    def check_answer(self, method: str, template: str, status: int, body: Any) -> None:
        """Check an answer's status and JSON body."""
        pointer = f"{_pointer(template)}/{method.lower()}/responses/{status}"
        response = self._lookup(pointer)
        assert response, f"{method} {template} never answers {status}"
        base = f"{_APP}{pointer}"
        if "$ref" in response:
            ref = response["$ref"]
            base = (
                f"{_APP}{ref}" if ref.startswith("#") else ref.replace("./", "file:///")
            )
            response = self._registry.resolver().lookup(base).contents
        if "application/json" not in response.get("content", {}):
            assert body is None, f"{method} {template} {status} has no JSON body"
            return
        self._validate(f"{base}/content/application~1json/schema", body)

    def check_event(self, event: Any) -> None:
        """Check the data of a server-sent event."""
        self._validate("#/components/schemas/ChangeEvent", event)

    def _lookup(self, pointer: str) -> Any:
        try:
            return self._registry.resolver(_APP).lookup(pointer).contents
        except Unresolvable:
            return None

    def _validate(self, ref: str, value: Any) -> None:
        if ref.startswith("#"):
            ref = f"{_APP}{ref}"
        errors = Draft202012Validator(
            {"$ref": ref}, registry=self._registry
        ).iter_errors(value)
        texts = [f"{'/'.join(map(str, e.absolute_path))}: {e.message}" for e in errors]
        assert not texts, f"{ref}: {texts}"


class _JsonLoader(yaml.SafeLoader):
    """YAML with the types of JSON."""


_JsonLoader.yaml_implicit_resolvers = {
    first: [(tag, regexp) for tag, regexp in resolvers if not tag.endswith("timestamp")]
    for first, resolvers in yaml.SafeLoader.yaml_implicit_resolvers.items()
}


def _pointer(template: str) -> str:
    return "#/paths/" + template.replace("~", "~0").replace("/", "~1")


def _path_pattern(template: str) -> re.Pattern[str]:
    return re.compile(re.sub(r"\{[^}]+\}", "[^/]+", template))
