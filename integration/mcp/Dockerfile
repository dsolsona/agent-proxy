FROM python:3.12-slim
RUN pip install --no-cache-dir mcp==1.26.0
COPY fixture.py /fixture.py
ENTRYPOINT ["python", "/fixture.py"]
